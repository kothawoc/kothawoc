package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path"
	"time"

	"personalsync/disk"
)

const (
	keptDir = internal + "/deleted"
	keptFor = 7 * 24 * time.Hour
)

func keptPath(p string) string {
	h := sha256.Sum256([]byte(p))
	return path.Join(keptDir, hex.EncodeToString(h[:]))
}

// discard deletes one file, or sets it aside if Options.Keep or Trash say so.
func (s *Store) discard(p string) error {
	if s.trash != nil && s.trash(p) {
		return s.toTrash(p)
	}
	if s.keepFor == nil || !s.keepFor(p) {
		return s.disk.Remove(p)
	}
	if err := s.disk.MkdirAll(keptDir); err != nil {
		return err
	}
	if err := s.disk.Rename(p, keptPath(p)); err != nil {
		return err
	}
	return s.disk.SetTime(keptPath(p), s.now())
}

// OpenKept opens a file as it is now, or as it was when it was deleted, if that
// was not long ago. Unlike Read, it neither looks for changes nor checks the
// content, and it can be used for large files.
func (s *Store) OpenKept(p string) (disk.File, error) {
	if err := checkPath(p); err != nil {
		return nil, err
	}
	// It can be moved in between, either way.
	for range 2 {
		for _, name := range []string{p, keptPath(p)} {
			if f, err := s.disk.Open(name); !errors.Is(err, fs.ErrNotExist) {
				return f, err
			}
		}
	}
	return nil, fs.ErrNotExist
}

func (s *Store) pruneKept() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if now.Sub(s.pruned) < time.Hour {
		return
	}
	s.pruned = now
	list, _ := s.disk.ReadDir(keptDir) // often there is none
	for _, e := range list {
		if i, err := e.Info(); err == nil && now.Sub(i.ModTime()) > keptFor {
			s.disk.Remove(path.Join(keptDir, e.Name()))
		}
	}
	s.pruneTrash()
}
