package store

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"time"
)

const (
	trashDir = internal + "/trash"
	trashFor = 30 * 24 * time.Hour
	// trashPart is how much of the free space it may use: a quarter.
	trashPart = 4
)

func trashPath(p string) string { return path.Join(trashDir, path.Base(keptPath(p))) }

// room for deleted files, or less than 0 if there is no limit.
func (s *Store) trashRoom() int64 {
	if s.free != nil {
		if free, err := s.free(); err == nil {
			return free / trashPart
		}
	}
	return -1
}

// toTrash sets a file aside, so that Restore can bring it back. Only the latest
// with each name is kept.
func (s *Store) toTrash(p string) error {
	st, err := s.disk.Lstat(p)
	if err != nil {
		return err
	}
	if room := s.trashRoom(); room >= 0 && st.Size() > room {
		return s.disk.Remove(p)
	}
	if err := s.disk.MkdirAll(trashDir); err != nil {
		return err
	}
	if err := s.disk.Rename(p, trashPath(p)); err != nil {
		return err
	}
	s.pruned = time.Time{} // look soon whether it is too much
	return s.disk.SetTime(trashPath(p), s.now())
}

// pruneTrash removes deleted files and earlier versions: what is too old or, the oldest first, too much.
func (s *Store) pruneTrash() {
	type old struct {
		fs.FileInfo
		dir string
	}
	var all []old
	for _, dir := range []string{trashDir, versionDir} {
		list, _ := s.disk.ReadDir(dir)
		for _, e := range list {
			if i, err := e.Info(); err == nil {
				all = append(all, old{i, dir})
			}
		}
	}
	slices.SortFunc(all, func(a, b old) int { return b.ModTime().Compare(a.ModTime()) })
	room, total := s.trashRoom(), int64(0)
	if room >= 0 { // what it uses now is not free, but could be
		for _, i := range all {
			room += i.Size() / trashPart
		}
	}
	count := map[string]int{} // of the versions of each file
	for _, i := range all {
		many := false
		if of, _, ok := versionTime(i.Name()); ok && i.dir == versionDir {
			count[of]++
			many = count[of] > mostVersions
		}
		if !many {
			total += i.Size()
		}
		if many || s.now().Sub(i.ModTime()) > trashFor || room >= 0 && total > room {
			s.disk.Remove(path.Join(i.dir, i.Name()))
		}
	}
}

// Deleted is a file that can be brought back.
type Deleted struct {
	Path string    `json:"path"`
	Size int64     `json:"size"`
	Time time.Time `json:"time"`
}

// Deleted lists the files that were deleted, by another device or with Remove, and
// are still here. The latest is first.
func (s *Store) Deleted() []Deleted {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, _ := s.disk.ReadDir(trashDir)
	if len(list) == 0 {
		return nil
	}
	all := map[string]fs.DirEntry{}
	for _, e := range list {
		all[e.Name()] = e
	}
	var out []Deleted
	for p, r := range s.index {
		if !r.Deleted {
			continue
		}
		if e := all[path.Base(trashPath(p))]; e != nil {
			if i, err := e.Info(); err == nil {
				out = append(out, Deleted{p, i.Size(), i.ModTime()})
			}
		}
	}
	slices.SortFunc(out, func(a, b Deleted) int { return cmp.Or(b.Time.Compare(a.Time), cmp.Compare(a.Path, b.Path)) })
	return out
}

// Restore brings a deleted file back, on all devices.
func (s *Store) Restore(p string) error {
	if err := checkPath(p); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(p, nil); err != nil {
		return err
	}
	if e := s.index[p]; e == nil || !e.Deleted {
		return fmt.Errorf("%s was not deleted, or there is a new file of that name", p)
	}
	if _, err := s.disk.Lstat(trashPath(p)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ErrGone
		}
		return err
	}
	if _, err := s.disk.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(err, fmt.Errorf("a folder %s is in the way", p))
	}
	if err := s.disk.MkdirAll(path.Dir(p)); err != nil {
		return err
	}
	if err := errors.Join(s.disk.SetTime(trashPath(p), s.now()), s.disk.Rename(trashPath(p), p), s.disk.SyncDir(path.Dir(p))); err != nil {
		return err
	}
	return s.refresh(p, nil)
}
