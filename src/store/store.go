// Package store tracks a folder of ordinary files so that it can be kept the
// same on several devices. It notices local changes and applies changes from
// other devices. It knows nothing about networks.
//
// Rules it keeps:
//   - A file is replaced whole or not at all.
//   - Content is never lost to a separate change elsewhere: the losing version
//     goes to .conflicts, which is synced like everything else.
//   - A folder that is missing or cannot be read is not taken as deleted.
package store

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"personalsync/disk"
	"personalsync/identity"
)

var (
	// ErrGone means the wanted content has since been replaced. Only the device
	// that had it can say so, and it will report the newer version.
	ErrGone = errors.New("content is no longer available")
	// ErrMismatch means the content received was not what was asked for. The
	// file may have changed while being sent, or the link may have broken, so
	// it must be asked for again.
	ErrMismatch = errors.New("content is incomplete or has changed")
	// ErrFolderMissing means the synced folder is not the one we knew, perhaps
	// because its disk is not mounted.
	ErrFolderMissing = errors.New("synced folder is missing or was replaced; if you removed it on purpose, also remove the profile's sync folder")
)

const (
	conflicts = ".conflicts"
	tmpDir    = internal + "/tmp"
	// settle is how old a file's time must be before we rely on it to show
	// that the file has not changed.
	settle = 2 * time.Second
)

type Store struct {
	self identity.ID
	log  *slog.Logger
	now  func() time.Time
	disk disk.FS // the synced folder

	partMu   sync.Mutex
	parts    map[string]bool // unfinished downloads in use
	free     func() (int64, error)
	expected int64 // what is still to come for them

	// WatchDir, if set, is called with each directory before it is read.
	WatchDir func(absolute string)

	scanning sync.Mutex // one scan at a time

	mu      sync.Mutex
	index   map[string]*entry
	seq     uint64
	epoch   string
	cursors map[identity.ID]Cursor
	journal journal
	changed chan struct{}
	history map[string][]Record // recent versions of files that can be merged
	merger  Merger
	keepFor func(path string) bool
	trash   func(path string) bool
	pruned  time.Time // when keptDir was last looked at
	// versions has when the last version of each file was kept, by versionName.
	versions map[string]time.Time
	warned   map[string]bool
	closed   bool

	skip Skip
	// counter counts this device's changes in place of self, if it is set. Once
	// files were forgotten, a new one of the same name is not the next version
	// of what this device had, but a separate one. So SetSkip picks another.
	counter identity.ID
	reset   chan struct{}          // closed when skip changes
	always  func(path string) bool // what cannot be left out
}

// Options are all optional.
type Options struct {
	Log *slog.Logger
	// Disk opens the synced folder. Default disk.Plain.
	Disk disk.Opener
	// Lines encrypts the index.
	Lines disk.Lines
	// Always, if set, has the paths that SetSkip must not leave out.
	Always func(path string) bool
	// Folder and Index are the names of the two folders in the profile. Default
	// "self" and "sync".
	Folder, Index string
	// Keep picks files that OpenKept can still open for some time after they were
	// deleted by another device or with Remove. They are not synced.
	Keep func(path string) bool
	// Trash picks files that Restore can bring back for some time.
	Trash func(path string) bool
	// Merge combines separate changes to files it knows about.
	Merge Merger
	// Free, if set, tells how much space there is. See ErrFull.
	Free func() (int64, error)
}

// Merger combines two versions of a file that were changed separately. win is
// the one to prefer where they clash. exact is false if anything in lose had to
// be dropped. base is the last version both were made from, or nil if that is not
// known; an error then keeps both versions. The result must depend only on the arguments, so that every
// device gets the same.
type Merger interface {
	Handles(path string) bool
	Merge(path string, base, win, lose []byte) (merged []byte, exact bool, err error)
}

// Mergers uses the first Merger that handles a file.
type Mergers []Merger

func (l Mergers) find(path string) Merger {
	for _, m := range l {
		if m.Handles(path) {
			return m
		}
	}
	return nil
}

func (l Mergers) Handles(path string) bool { return l.find(path) != nil }

func (l Mergers) Merge(path string, base, win, lose []byte) ([]byte, bool, error) {
	return l.find(path).Merge(path, base, win, lose)
}

// Open tracks the synced folder in the profile folder dir, creating it the
// first time.
func Open(dir string, self identity.ID, o Options) (*Store, error) {
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if o.Disk == nil {
		o.Disk = disk.Plain
	}
	s := &Store{
		self: self, log: log, now: time.Now,
		index: map[string]*entry{}, cursors: map[identity.ID]Cursor{},
		changed: make(chan struct{}), warned: map[string]bool{},
		parts: map[string]bool{}, free: o.Free,
		history: map[string][]Record{}, merger: o.Merge, keepFor: o.Keep, trash: o.Trash,
		reset: make(chan struct{}), always: o.Always,
	}
	if s.always == nil {
		s.always = func(string) bool { return false }
	}
	index := filepath.Join(dir, cmp.Or(o.Index, "sync"))
	if err := os.MkdirAll(index, 0o700); err != nil {
		return nil, err
	}
	folder := filepath.Join(dir, cmp.Or(o.Folder, "self"))
	s.journal.seal = o.Lines
	var err error
	if s.journal.disk, err = disk.Plain(index); err != nil {
		return nil, err
	}
	opened := false
	defer func() {
		if !opened {
			s.journal.disk.Close()
			if s.disk != nil {
				s.disk.Close()
			}
		}
	}()
	next := map[string]Record{}
	err = s.loadJournal(next)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(folder, 0o700); err != nil {
			return nil, err
		}
		d, err := o.Disk(folder)
		if err != nil {
			return nil, err
		}
		if err := errors.Join(d.MkdirAll(internal), d.Close()); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	}
	if s.disk, err = o.Disk(folder); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = ErrFolderMissing
		}
		return nil, err
	}
	if err := s.present(); err != nil {
		return nil, err
	}
	finished := s.finish(next)
	// Left over from an interrupted run.
	err = errors.Join(s.disk.MkdirAll(tmpDir), s.prune(nil), s.disk.MkdirAll(historyDir), s.compact())
	if err != nil {
		return nil, err
	}
	for _, r := range finished {
		s.remember(r)
	}
	s.pruneKept()
	opened = true
	return s, nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	err := errors.Join(s.journal.f.Sync(), s.write(line{Clean: true}), s.journal.f.Sync())
	s.closed = true
	return errors.Join(err, s.journal.f.Close(), s.journal.disk.Close(), s.disk.Close())
}

// Folder is the absolute path of the synced folder.
func (s *Store) Folder() string { return s.disk.Path() }

// present checks that the folder is still the one we set up.
func (s *Store) present() error {
	st, err := os.Stat(s.disk.Real(internal))
	if err != nil || !st.IsDir() {
		return ErrFolderMissing
	}
	return nil
}

// Changed returns a channel that is closed at the next change to any record.
func (s *Store) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

// Change is a record and its place in this device's sequence.
type Change struct {
	Seq    uint64
	Record Record
	// Leaving means that this device will remove the file when others have it.
	Leaving bool
}

// Since returns records changed after c, oldest first. If c is from another
// epoch, or ahead of us, it returns everything.
func (s *Store) Since(c Cursor) (epoch string, out []Change) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.Epoch != s.epoch || c.Seq > s.seq {
		c.Seq = 0
	}
	for _, e := range s.index {
		if e.Seq > c.Seq {
			out = append(out, Change{e.Seq, e.Record, s.skip.folder(e.Path)})
		}
	}
	slices.SortFunc(out, func(a, b Change) int { return cmp.Compare(a.Seq, b.Seq) })
	return s.epoch, out
}

// Cursor returns how much of another device's records we have dealt with.
func (s *Store) Cursor(peer identity.ID) Cursor {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cursors[peer]
}

// SetCursor stores how far a session got. If that has ended it does nothing.
func (s *Store) SetCursor(peer identity.ID, c Cursor, x Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cursors[peer] == c || !s.current(&x) {
		return nil
	}
	s.cursors[peer] = c
	return s.write(line{Peer: &peer, Cursor: &c})
}

// OpenContent opens a file if it still has the given content. The caller must
// check the hash of what it reads, as the file can change meanwhile.
func (s *Store) OpenContent(p string, h Hash) (disk.File, error) {
	if err := checkPath(p); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(p, nil); err != nil {
		return nil, err
	}
	if e := s.index[p]; e == nil || e.Deleted || e.Hash != h {
		return nil, ErrGone
	}
	return s.disk.Open(p)
}

// Present opens a file as it is here, whatever version that is. Without one it returns nil.
func (s *Store) Present(p string) (disk.File, int64) {
	s.mu.Lock()
	e := s.index[p]
	here := e != nil && !e.Deleted
	s.mu.Unlock()
	if !here {
		return nil, 0
	}
	f, err := s.disk.Open(p)
	if err != nil {
		return nil, 0
	}
	i, err := f.Stat()
	if err != nil || !i.Mode().IsRegular() {
		f.Close()
		return nil, 0
	}
	return f, i.Size()
}

// Scan finds local changes.
func (s *Store) Scan(ctx context.Context) error {
	s.scanning.Lock()
	defer s.scanning.Unlock()
	if err := s.present(); err != nil {
		return err
	}
	s.pruneKept()
	seen := map[string]fs.FileInfo{}
	var unread []string // directories we could not read
	s.walk(ctx, ".", seen, &unread)
	if err := ctx.Err(); err != nil {
		return err
	}
	// The disk could have gone away while we looked.
	if err := s.present(); err != nil {
		return err
	}

	var missing, check []string
	s.mu.Lock()
	for p, e := range s.index {
		if _, ok := seen[p]; !ok && !e.Deleted && !slices.ContainsFunc(unread, func(d string) bool {
			return d == "." || strings.HasPrefix(p, d+"/")
		}) {
			missing = append(missing, p)
		}
	}
	for p, st := range seen {
		if !s.known(p, st) && !s.ignored(p) {
			check = append(check, p)
		}
	}
	s.mu.Unlock()
	slices.Sort(missing)
	slices.Sort(check)

	// Deletions first, so that a file replaced by a directory of the same name
	// reaches other devices in a workable order.
	var errs []error
	for _, p := range missing {
		s.mu.Lock()
		errs = append(errs, s.refresh(p, nil))
		s.mu.Unlock()
	}
	for _, p := range check {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := s.hashFile(p) // may be slow, so not while locked
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		s.mu.Lock()
		errs = append(errs, s.refresh(p, h))
		s.mu.Unlock()
	}
	return errors.Join(errs...)
}

func (s *Store) walk(ctx context.Context, dir string, seen map[string]fs.FileInfo, unread *[]string) {
	if ctx.Err() != nil {
		return
	}
	if s.WatchDir != nil {
		s.WatchDir(s.disk.Real(dir))
	}
	list, err := s.disk.ReadDir(dir)
	if err != nil {
		s.warnOnce(dir, "cannot read folder", err)
		*unread = append(*unread, dir)
		// Carry on with whatever was listed.
	}
	for _, de := range list {
		p := path.Join(dir, de.Name())
		if p == internal {
			continue
		}
		if err := checkPath(p); err != nil {
			s.warnOnce(p, "not syncing", err)
			continue
		}
		switch {
		case de.IsDir() && s.skipDir(p):
		case de.IsDir():
			s.walk(ctx, p, seen, unread)
		case de.Type().IsRegular():
			st, err := de.Info()
			if err == nil {
				seen[p] = st
			} else if !errors.Is(err, fs.ErrNotExist) {
				*unread = append(*unread, p)
			}
		default:
			s.warnOnce(p, "not syncing", errors.New("not an ordinary file"))
		}
	}
}

func (s *Store) warnOnce(p, msg string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.warned[p] {
		s.warned[p] = true
		s.log.Warn(msg, "path", p, "reason", err)
	}
}

// known reports whether the index is up to date for a file, going by its size
// and time.
func (s *Store) known(p string, st fs.FileInfo) bool {
	e := s.index[p]
	return e != nil && !e.Deleted && e.Size == st.Size() && e.MTime == st.ModTime().UnixNano() &&
		e.Hashed-e.MTime > int64(settle)
}

type hashed struct {
	hash Hash
	info fs.FileInfo
	at   time.Time
}

// hashFile reads a file, making sure it did not change meanwhile.
func (s *Store) hashFile(p string) (*hashed, error) {
	at := time.Now()
	f, err := s.disk.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not an ordinary file", p)
	}
	w := sha256.New()
	n, err := io.Copy(w, f)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if n != after.Size() || !sameState(before, after) {
		return nil, fmt.Errorf("%s: %w", p, errBusy)
	}
	return &hashed{Hash(w.Sum(nil)), after, at}, nil
}

// errBusy means a file is being written. A later scan will get it.
var errBusy = errors.New("file is being changed")

func sameState(a, b fs.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// refresh records any local change to one file. h may give its hash, to avoid
// hashing while locked; it is ignored if out of date. Call with mu held.
func (s *Store) refresh(p string, h *hashed) error {
	e := s.index[p]
	if s.ignored(p) {
		return nil
	}
	st, err := s.disk.Lstat(p)
	if missing(err) || err == nil && !st.Mode().IsRegular() {
		if e == nil || e.Deleted {
			return nil
		}
		if err := s.present(); err != nil {
			return err
		}
		if s.skip.folder(p) {
			return s.drop(p) // not a deletion: see there
		}
		return s.commit(entry{Record: Record{
			Path: p, Deleted: true, Version: s.bump(e.Version), By: s.self,
			Modified: max(s.now().UnixMilli(), e.Modified+1),
		}})
	}
	if err != nil {
		return err
	}
	if s.known(p, st) {
		return nil
	}
	if h == nil || !sameState(h.info, st) {
		if h, err = s.hashFile(p); err != nil {
			return err
		}
	}
	mtime := h.info.ModTime()
	if e != nil && !e.Deleted && e.Hash == h.hash {
		// Only its time changed. Nothing to tell other devices.
		n := *e
		n.MTime, n.Hashed = mtime.UnixNano(), h.at.UnixNano()
		if e.MTime == n.MTime && n.Hashed-n.MTime <= int64(settle) {
			return nil
		}
		s.index[p] = &n
		return s.write(line{Entry: &n})
	}
	r := Record{Path: p, Hash: h.hash, Size: h.info.Size(), By: s.self}
	r.Modified = min(mtime.UnixMilli(), s.now().UnixMilli())
	var old Version
	if e != nil {
		old = e.Version
		r.Modified = max(r.Modified, e.Modified+1)
	}
	r.Version = s.bump(old)
	return s.commit(entry{Record: r, MTime: mtime.UnixNano(), Hashed: h.at.UnixNano()})
}

func missing(err error) bool {
	// The second case is a parent directory replaced by a file.
	return errors.Is(err, fs.ErrNotExist) || isNotDir(err)
}

// bump counts a change by this device. Using the time keeps counts rising even
// if the index is lost and starts again.
func (s *Store) bump(v Version) Version {
	out := join(Version{}, v)
	id := s.self
	if s.counter != (identity.ID{}) {
		id = s.counter
	}
	out[id] = max(out[id]+1, uint64(max(s.now().UnixMilli(), 1)))
	return out
}

// commit makes e the current state of its file. Call with mu held.
func (s *Store) commit(e entry) error {
	s.seq++
	e.Seq = s.seq
	if err := s.write(line{Entry: &e}); err != nil {
		return err
	}
	s.index[e.Path] = &e
	s.remember(e.Record)
	close(s.changed)
	s.changed = make(chan struct{})
	return nil
}
