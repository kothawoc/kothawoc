package dav

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"golang.org/x/net/webdav"

	"personalsync/disk"
)

// Files is where the synced folder is, for file managers. Other programs need
// it if the files are encrypted.
const Files = "/files/"

// hidden are the parts of the folder that are not the user's files.
var hidden = []string{".sync", "secrets"}

func filesHandler(d disk.FS) http.Handler {
	h := &webdav.Handler{Prefix: strings.TrimSuffix(Files, "/"), FileSystem: folder{d}, LockSystem: webdav.NewMemLS()}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "MOVE" || r.Method == "COPY" {
			if code := movable(d, r); code != 0 {
				http.Error(w, http.StatusText(code), code)
				return
			}
		}
		b := &body{ReadCloser: r.Body}
		r = r.WithContext(context.WithValue(r.Context(), bodyKey{}, b))
		r.Body = b
		h.ServeHTTP(w, r)
	})
}

// movable returns 0, or why a file or folder cannot be moved or copied. The library
// would first delete what is at the destination, and only then find out.
func movable(d disk.FS, r *http.Request) int {
	to, err := url.Parse(r.Header.Get("Destination"))
	if err != nil {
		return http.StatusBadRequest
	}
	a, b := path.Clean(r.URL.Path), path.Clean(to.Path)
	if a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/") {
		return http.StatusForbidden
	}
	name, err := folder{d}.name(strings.TrimPrefix(a+"/", Files))
	if err == nil {
		_, err = d.Lstat(name)
	}
	if err != nil {
		return http.StatusNotFound
	}
	return 0
}

// body remembers whether an upload was cut off.
type body struct {
	io.ReadCloser
	err error
}

type bodyKey struct{}

func (b *body) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		b.err = err
	}
	return n, err
}

type folder struct{ d disk.FS }

func (f folder) name(p string) (string, error) {
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	if p == "" {
		return ".", nil
	}
	first, _, _ := strings.Cut(p, "/")
	for _, h := range hidden {
		if first == h {
			return "", fs.ErrNotExist
		}
	}
	return p, nil
}

func (f folder) Mkdir(_ context.Context, name string, _ os.FileMode) error {
	p, err := f.name(name)
	if err != nil {
		return err
	}
	if _, err := f.d.Lstat(p); err == nil {
		return fs.ErrExist
	}
	if _, err := f.d.Lstat(path.Dir(p)); err != nil {
		return err
	}
	return f.d.MkdirAll(p)
}

func (f folder) RemoveAll(_ context.Context, name string) error {
	p, err := f.name(name)
	if err != nil {
		return err
	}
	if p == "." {
		return fs.ErrPermission
	}
	return f.d.RemoveAll(p)
}

func (f folder) Rename(_ context.Context, from, to string) error {
	a, err1 := f.name(from)
	b, err2 := f.name(to)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	if a == "." || b == "." {
		return fs.ErrPermission
	}
	return f.d.Rename(a, b)
}

func (f folder) Stat(_ context.Context, name string) (fs.FileInfo, error) {
	p, err := f.name(name)
	if err != nil {
		return nil, err
	}
	i, err := f.d.Lstat(p)
	if err == nil && !i.IsDir() && !i.Mode().IsRegular() {
		return nil, fs.ErrPermission // links could lead anywhere
	}
	return i, err
}

func (f folder) OpenFile(ctx context.Context, name string, flag int, _ os.FileMode) (webdav.File, error) {
	p, err := f.name(name)
	if err != nil {
		return nil, err
	}
	if flag&os.O_CREATE != 0 {
		// Nobody may see a file that is only half there.
		if i, err := f.d.Lstat(path.Dir(p)); err != nil || !i.IsDir() {
			return nil, errors.Join(err, fs.ErrNotExist)
		}
		if i, err := f.d.Lstat(p); err == nil && !i.Mode().IsRegular() {
			return nil, fs.ErrPermission
		}
		tmp := ".sync/tmp/webdav-" + rand.Text()
		w, err := f.d.Create(tmp)
		if err != nil {
			return nil, err
		}
		b, _ := ctx.Value(bodyKey{}).(*body)
		return &upload{File: w, d: f.d, tmp: tmp, name: p, body: b}, nil
	}
	i, err := f.Stat(ctx, name)
	if err != nil {
		return nil, err
	}
	if i.IsDir() {
		return &file{f: f, name: p, info: i}, nil
	}
	r, err := f.d.Open(p)
	if err != nil {
		return nil, err
	}
	return &file{File: r, f: f, name: p, info: i, SectionReader: io.NewSectionReader(r, 0, i.Size())}, nil
}

// file is a file or folder to read.
type file struct {
	disk.File // nil for a folder
	*io.SectionReader
	f    folder
	name string
	info fs.FileInfo
	list []fs.FileInfo
	read bool
}

func (f *file) Read(p []byte) (int, error) {
	if f.SectionReader == nil {
		return 0, fs.ErrInvalid
	}
	return f.SectionReader.Read(p)
}

func (f *file) Seek(off int64, how int) (int64, error) {
	if f.SectionReader == nil {
		return 0, fs.ErrInvalid
	}
	return f.SectionReader.Seek(off, how)
}

func (f *file) ReadAt(p []byte, off int64) (int, error) { return f.SectionReader.ReadAt(p, off) }
func (f *file) Write([]byte) (int, error)               { return 0, fs.ErrPermission }
func (f *file) Stat() (fs.FileInfo, error)              { return f.info, nil }

func (f *file) Close() error {
	if f.File == nil {
		return nil
	}
	return f.File.Close()
}

func (f *file) Readdir(n int) ([]fs.FileInfo, error) {
	if !f.read {
		f.read = true
		list, err := f.f.d.ReadDir(f.name)
		if err != nil && len(list) == 0 {
			return nil, err
		}
		for _, e := range list {
			if _, err := f.f.name(path.Join(f.name, e.Name())); err != nil || !e.IsDir() && !e.Type().IsRegular() {
				continue
			}
			if i, err := e.Info(); err == nil {
				f.list = append(f.list, i)
			}
		}
	}
	if n <= 0 || n > len(f.list) {
		if n > 0 && len(f.list) == 0 {
			return nil, io.EOF
		}
		n = len(f.list)
	}
	out := f.list[:n]
	f.list = f.list[n:]
	return out, nil
}

// upload gets its name when it is complete.
type upload struct {
	disk.File
	d         disk.FS
	tmp, name string
	body      *body
	size      int64
	failed    error
}

func (u *upload) Write(p []byte) (int, error) {
	n, err := u.File.Write(p)
	u.size += int64(n)
	u.failed = errors.Join(u.failed, err)
	return n, err
}

func (u *upload) Seek(off int64, how int) (int64, error) {
	if off == 0 && how == io.SeekCurrent || off == u.size && how == io.SeekStart {
		return u.size, nil
	}
	return 0, fs.ErrInvalid
}

func (u *upload) Readdir(int) ([]fs.FileInfo, error) { return nil, fs.ErrInvalid }

func (u *upload) Close() error {
	err := u.failed
	if u.body != nil {
		err = errors.Join(err, u.body.err)
	}
	if err == nil {
		err = u.File.Sync()
	}
	if err = errors.Join(err, u.File.Close()); err == nil {
		err = u.d.Rename(u.tmp, u.name)
	}
	if err != nil {
		u.d.Remove(u.tmp)
	}
	return err
}
