//go:build linux && !android

package mount

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	iofs "io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"personalsync/dav"
	"personalsync/disk"
)

// Folder is one that is shown.
type Folder struct {
	at     string
	server *fuse.Server
	r      *root
}

// Possible says whether the system has what is needed.
func Possible() bool {
	_, err := helper()
	if _, no := os.Stat("/dev/fuse"); no != nil {
		return false
	}
	return err == nil
}

func helper() (string, error) {
	p, err := exec.LookPath("fusermount3")
	if err != nil {
		p, err = exec.LookPath("fusermount")
	}
	return p, err
}

// Open shows d at the folder at, which is made.
func Open(d disk.FS, at string, log *slog.Logger) (io.Closer, error) {
	f, err := open(d, at, log, false)
	if err != nil {
		return nil, err // not a nil *Folder in an io.Closer
	}
	return f, nil
}

func open(d disk.FS, at string, log *slog.Logger, direct bool) (*Folder, error) {
	if !direct && !Possible() {
		return nil, ErrMissing
	}
	if _, err := os.Lstat(at); errors.Is(err, syscall.ENOTCONN) {
		detach(at) // left by one that crashed
	}
	if err := os.MkdirAll(at, 0o700); err != nil {
		return nil, err
	}
	if l, err := os.ReadDir(at); err != nil || len(l) > 0 {
		return nil, errors.Join(err, errors.New(at+" is not empty"))
	}
	r := &root{d: d, log: log, open: map[*node]bool{}}
	r.node.r = r
	short := time.Second // other devices change files too
	s, err := fs.Mount(at, &r.node, &fs.Options{
		EntryTimeout: &short, AttrTimeout: &short,
		UID: uint32(os.Getuid()), GID: uint32(os.Getgid()),
		MountOptions: fuse.MountOptions{Name: "personalsync", FsName: "personalsync", DisableXAttrs: true, DirectMountStrict: direct},
	})
	if err != nil {
		return nil, err
	}
	return &Folder{at: at, server: s, r: r}, nil
}

func detach(at string) error {
	p, err := helper()
	if err != nil {
		return err
	}
	return exec.Command(p, "-u", "-z", at).Run()
}

// Close saves what programs have written, and takes the folder away, also if it
// is in use.
func (f *Folder) Close() error {
	f.r.saveAll()
	err := f.server.Unmount()
	if err != nil {
		if err = detach(f.at); err != nil {
			err = errors.Join(err, syscall.Unmount(f.at, syscall.MNT_DETACH))
		}
		f.r.saveAll()
	}
	os.Remove(f.at)
	return err
}

type root struct {
	node
	d    disk.FS
	log  *slog.Logger
	mu   sync.Mutex
	open map[*node]bool // being changed
}

func (r *root) saveAll() {
	r.mu.Lock()
	var l []*node
	for n := range r.open {
		l = append(l, n)
	}
	r.mu.Unlock()
	for _, n := range l {
		n.mu.Lock()
		if err := n.save(); err != nil {
			r.log.Error("file was not saved", "err", err)
		}
		n.mu.Unlock()
	}
}

// node is a file or folder.
type node struct {
	fs.Inode
	r *root

	mu      sync.Mutex
	w       *work // while it is being changed
	users   int   // of w
	unsaved bool
	gone    bool
	moved   atomic.Pointer[[2]string] // from and to, as the tree learns of it a moment later
	time    time.Time                 // what a program set, until it is saved
}

var _ = interface {
	fs.NodeLookuper
	fs.NodeReaddirer
	fs.NodeGetattrer
	fs.NodeSetattrer
	fs.NodeOpener
	fs.NodeCreater
	fs.NodeReader
	fs.NodeWriter
	fs.NodeFlusher
	fs.NodeFsyncer
	fs.NodeReleaser
	fs.NodeMkdirer
	fs.NodeUnlinker
	fs.NodeRmdirer
	fs.NodeRenamer
	fs.NodeStatfser
}((*node)(nil))

func errno(err error) syscall.Errno {
	var e syscall.Errno
	switch {
	case err == nil:
		return 0
	case errors.As(err, &e):
		return e
	case errors.Is(err, iofs.ErrNotExist):
		return syscall.ENOENT
	case errors.Is(err, iofs.ErrExist):
		return syscall.EEXIST
	case errors.Is(err, iofs.ErrPermission):
		return syscall.EACCES
	}
	return syscall.EIO
}

func (n *node) path() string {
	p := n.Path(nil)
	if p == "" {
		return "."
	}
	if m := n.moved.Load(); m != nil && m[0] == p {
		return m[1]
	}
	return p
}

func (n *node) child(name string) (string, syscall.Errno) {
	p := path.Join(n.path(), name)
	if dav.Hidden(p) {
		return "", syscall.EACCES
	}
	return p, 0
}

func fill(i iofs.FileInfo, a *fuse.Attr) {
	a.Mode = syscall.S_IFREG | 0o600
	a.Nlink = 1
	if i.IsDir() {
		a.Mode = syscall.S_IFDIR | 0o700
	} else {
		a.Size = uint64(i.Size())
	}
	a.Blocks = (a.Size + 511) / 512
	t := i.ModTime()
	a.SetTimes(&t, &t, &t)
}

func shown(i iofs.FileInfo) bool { return i.IsDir() || i.Mode().IsRegular() } // links could lead anywhere

// add makes the entry for a child, or finds it again.
func (n *node) add(ctx context.Context, name string, i iofs.FileInfo, out *fuse.EntryOut) *fs.Inode {
	fill(i, &out.Attr)
	mode := out.Attr.Mode & syscall.S_IFMT
	if c := n.GetChild(name); c != nil && c.Mode() == mode {
		if k := c.Operations().(*node); k != nil {
			k.mu.Lock()
			k.during(&out.Attr)
			k.mu.Unlock()
		}
		return c
	}
	return n.NewInode(ctx, &node{r: n.r}, fs.StableAttr{Mode: mode})
}

// during corrects what is known of a file that is being changed.
func (n *node) during(a *fuse.Attr) {
	if n.w != nil {
		a.Size = uint64(n.w.Size())
		a.Blocks = (a.Size + 511) / 512
	}
	if !n.time.IsZero() {
		a.SetTimes(&n.time, &n.time, &n.time)
	}
}

func (n *node) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	p, e := n.child(name)
	if e != 0 {
		return nil, syscall.ENOENT
	}
	i, err := n.r.d.Lstat(p)
	if err != nil {
		return nil, errno(err)
	}
	if !shown(i) {
		return nil, syscall.ENOENT
	}
	return n.add(ctx, name, i, out), 0
}

func (n *node) Readdir(context.Context) (fs.DirStream, syscall.Errno) {
	dir := n.path()
	l, err := n.r.d.ReadDir(dir)
	if err != nil && len(l) == 0 {
		return nil, errno(err)
	}
	var out []fuse.DirEntry
	for _, e := range l {
		if dav.Hidden(path.Join(dir, e.Name())) || !e.IsDir() && !e.Type().IsRegular() {
			continue
		}
		mode := uint32(syscall.S_IFREG)
		if e.IsDir() {
			mode = syscall.S_IFDIR
		}
		out = append(out, fuse.DirEntry{Name: e.Name(), Mode: mode})
	}
	return fs.NewListDirStream(out), 0
}

func (n *node) Getattr(_ context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.gone && n.w != nil {
		out.Mode = syscall.S_IFREG | 0o600
	} else {
		i, err := n.r.d.Lstat(n.path())
		if err != nil {
			return errno(err)
		}
		fill(i, &out.Attr)
	}
	n.during(&out.Attr)
	return 0
}

func (n *node) Setattr(ctx context.Context, h fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	if size, ok := in.GetSize(); ok {
		if err := n.change(size == 0); err != nil {
			return errno(err)
		}
		n.mu.Lock()
		err := n.w.Truncate(int64(size))
		n.unsaved, n.time = true, time.Time{}
		n.mu.Unlock()
		if err := errors.Join(err, n.leave()); err != nil {
			return errno(err)
		}
	}
	if t, ok := in.GetMTime(); ok {
		n.mu.Lock()
		if n.w != nil {
			n.time, n.unsaved = t, true
		} else if err := n.r.d.SetTime(n.path(), t); err != nil {
			n.mu.Unlock()
			return errno(err)
		}
		n.mu.Unlock()
	}
	// Who may read it is always the same, and programs need not know.
	return n.Getattr(ctx, h, out)
}

// handle is a file that a program has open.
type handle struct {
	f       disk.File // to read, nil if it can change the file
	changes bool
}

func (n *node) Open(_ context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	n.mu.Lock()
	busy := n.w != nil
	n.mu.Unlock()
	if flags&syscall.O_ACCMODE != syscall.O_RDONLY || busy {
		if err := n.change(flags&syscall.O_TRUNC != 0); err != nil {
			return nil, 0, errno(err)
		}
		return &handle{changes: true}, 0, 0
	}
	f, err := n.r.d.Open(n.path())
	if err != nil {
		return nil, 0, errno(err)
	}
	return &handle{f: f}, 0, 0
}

// change makes the file ready for changes, until leave.
func (n *node) change(empty bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.w == nil {
		if err := n.r.d.MkdirAll(".sync/tmp"); err != nil {
			return err
		}
		w, err := newWork(n.r.d.Real(".sync/tmp"))
		if err != nil {
			return err
		}
		if !empty {
			f, err := n.r.d.Open(n.path())
			if err == nil {
				_, err = io.CopyBuffer(io.NewOffsetWriter(w, 0), struct{ io.Reader }{f}, make([]byte, 1<<18))
				f.Close()
			}
			if err != nil {
				w.Close()
				return err
			}
		}
		n.w, n.unsaved, n.time = w, empty, time.Time{}
		n.r.mu.Lock()
		n.r.open[n] = true
		n.r.mu.Unlock()
	} else if empty {
		if err := n.w.Truncate(0); err != nil {
			return err
		}
		n.unsaved = true
	}
	n.users++
	return nil
}

func (n *node) leave() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	err := n.save()
	if n.users--; n.users == 0 {
		n.r.mu.Lock()
		delete(n.r.open, n)
		n.r.mu.Unlock()
		n.w.Close()
		n.w, n.time = nil, time.Time{}
	}
	return err
}

// save puts the file in its place, all at once. Nobody sees half of it.
func (n *node) save() (err error) {
	if n.w == nil || !n.unsaved || n.gone {
		return nil
	}
	tmp := ".sync/tmp/mount-" + rand.Text()
	f, err := n.r.d.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.CopyBuffer(struct{ io.Writer }{f}, io.NewSectionReader(n.w, 0, n.w.Size()), make([]byte, 1<<18))
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil && !n.time.IsZero() {
		err = n.r.d.SetTime(tmp, n.time)
	}
	if err == nil {
		err = n.r.d.Rename(tmp, n.path())
	}
	if err != nil {
		n.r.d.Remove(tmp)
		return err
	}
	n.unsaved = false
	return nil
}

func (n *node) Create(ctx context.Context, name string, flags, _ uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	p, e := n.child(name)
	if e != 0 {
		return nil, nil, 0, e
	}
	i, err := n.r.d.Lstat(p)
	there := err == nil // it came from another device just now
	switch {
	case there && flags&syscall.O_EXCL != 0:
		return nil, nil, 0, syscall.EEXIST
	case there && !i.Mode().IsRegular():
		return nil, nil, 0, syscall.EISDIR
	case !there:
		// Empty until it is closed.
		var f disk.File
		if f, err = n.r.d.Create(p); err == nil {
			err = errors.Join(f.Sync(), f.Close())
		}
		if err == nil {
			i, err = n.r.d.Lstat(p)
		}
	}
	if err != nil {
		return nil, nil, 0, errno(err)
	}
	c := n.add(ctx, name, i, out)
	n.AddChild(name, c, true)
	k := c.Operations().(*node)
	if err := k.change(there && flags&syscall.O_TRUNC != 0); err != nil {
		return nil, nil, 0, errno(err)
	}
	k.mu.Lock()
	k.during(&out.Attr)
	k.mu.Unlock()
	return c, &handle{changes: true}, 0, 0
}

func (n *node) Read(_ context.Context, h fs.FileHandle, b []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	var from io.ReaderAt = h.(*handle).f
	if h.(*handle).changes {
		from = n.w
	}
	k, err := from.ReadAt(b, off)
	if err != nil && err != io.EOF {
		return nil, errno(err)
	}
	return fuse.ReadResultData(b[:k]), 0
}

func (n *node) Write(_ context.Context, h fs.FileHandle, b []byte, off int64) (uint32, syscall.Errno) {
	if !h.(*handle).changes {
		return 0, syscall.EBADF
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	k, err := n.w.WriteAt(b, off)
	n.unsaved, n.time = true, time.Time{}
	return uint32(k), errno(err)
}

// Flush is when a program closes the file, and can still be told of an error.
func (n *node) Flush(context.Context, fs.FileHandle) syscall.Errno {
	n.mu.Lock()
	defer n.mu.Unlock()
	return errno(n.save())
}

func (n *node) Fsync(ctx context.Context, h fs.FileHandle, _ uint32) syscall.Errno {
	return n.Flush(ctx, h)
}

func (n *node) Release(_ context.Context, h fs.FileHandle) syscall.Errno {
	if x := h.(*handle); x.changes {
		return errno(n.leave())
	} else {
		return errno(x.f.Close())
	}
}

func (n *node) Mkdir(ctx context.Context, name string, _ uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	p, e := n.child(name)
	if e != 0 {
		return nil, e
	}
	if err := n.r.d.MkdirAll(p); err != nil {
		return nil, errno(err)
	}
	i, err := n.r.d.Lstat(p)
	if err != nil {
		return nil, errno(err)
	}
	return n.add(ctx, name, i, out), 0
}

func (n *node) Unlink(_ context.Context, name string) syscall.Errno {
	p, e := n.child(name)
	if e != 0 {
		return e
	}
	if err := n.r.d.Remove(p); err != nil {
		return errno(err)
	}
	n.forget(name)
	return 0
}

// forget makes sure that a file which is still open does not come back.
func (n *node) forget(name string) {
	if c := n.GetChild(name); c != nil {
		k := c.Operations().(*node)
		k.mu.Lock()
		k.gone = true
		k.mu.Unlock()
	}
}

func (n *node) Rmdir(_ context.Context, name string) syscall.Errno {
	p, e := n.child(name)
	if e != 0 {
		return e
	}
	return errno(n.r.d.Remove(p))
}

func (n *node) Rename(_ context.Context, name string, to fs.InodeEmbedder, as string, flags uint32) syscall.Errno {
	t, ok := to.EmbeddedInode().Operations().(*node)
	if !ok {
		return syscall.EXDEV
	}
	a, e1 := n.child(name)
	b, e2 := t.child(as)
	if e1 != 0 || e2 != 0 {
		return syscall.EACCES
	}
	if flags&^1 != 0 { // swapping two files
		return syscall.EINVAL
	}
	from, err := n.r.d.Lstat(a)
	if err != nil {
		return errno(err)
	}
	if over, err := n.r.d.Lstat(b); err == nil {
		switch {
		case flags&1 != 0: // not over another one
			return syscall.EEXIST
		case over.IsDir() && !from.IsDir():
			return syscall.EISDIR
		case !over.IsDir() && from.IsDir():
			return syscall.ENOTDIR
		case over.IsDir():
			if l, err := n.r.d.ReadDir(b); err != nil || len(l) > 0 {
				return syscall.ENOTEMPTY
			}
			if err := n.r.d.Remove(b); err != nil {
				return errno(err)
			}
		}
	}
	// Nothing may be saved under the old name between the two.
	var k *node
	if c := n.GetChild(name); c != nil {
		k = c.Operations().(*node)
		k.mu.Lock()
		defer k.mu.Unlock()
		if err := k.save(); err != nil {
			return errno(err)
		}
	}
	t.forget(as)
	if err := n.r.d.Rename(a, b); err != nil {
		return errno(err)
	}
	if k != nil {
		k.moved.Store(&[2]string{a, b})
	}
	return 0
}

func (n *node) Statfs(_ context.Context, out *fuse.StatfsOut) syscall.Errno {
	var s syscall.Statfs_t
	if err := syscall.Statfs(n.r.d.Path(), &s); err != nil {
		return errno(err)
	}
	out.FromStatfsT(&s)
	return 0
}
