package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
)

// Fetch gets a file's content from the device that sent r. It returns ErrGone
// if the content has been replaced.
type Fetch func(ctx context.Context, r Record) (io.ReadCloser, error)

// Apply takes in a record from another device, fetching the content if it is
// needed. Records may arrive in any order and any number of times. It reports
// whether anything changed here.
func (s *Store) Apply(ctx context.Context, r Record, fetch Fetch) (bool, error) {
	return s.ApplyFrom(ctx, r, fetch, nil)
}

// ApplyFrom is Apply for a record from a device that has the file now, and will
// keep it. holder is the session in which it said so, or nil if it did not.
func (s *Store) ApplyFrom(ctx context.Context, r Record, fetch Fetch, holder *Session) (bool, error) {
	if err := r.check(); err != nil {
		return false, err
	}
	var tmp string
	defer func() {
		if tmp != "" {
			s.disk.Remove(tmp)
		}
	}()
	for {
		s.mu.Lock()
		changed, err := s.apply(r, tmp, holder)
		s.mu.Unlock()
		if !errors.Is(err, errNeedContent) {
			return changed, err
		}
		if tmp, err = s.download(ctx, r, fetch); err != nil {
			return false, err
		}
		// Things may have changed during the download, so decide again.
	}
}

var errNeedContent = errors.New("content needed")

// apply does one attempt. tmp is a file with r's content, or empty.
func (s *Store) apply(r Record, tmp string, holder *Session) (bool, error) {
	if err := s.present(); err != nil {
		return false, err
	}
	// Notice any local change first, so that it is not overwritten.
	if err := s.refresh(r.Path, nil); err != nil {
		return false, err
	}
	have := s.index[r.Path]
	if s.unwanted(have, r) {
		return false, nil
	}
	if s.skip.folder(r.Path) {
		if s.current(holder) && r.Version.includes(have.Version) {
			return true, s.drop(r.Path)
		}
		// Merging is for a device that keeps the result.
		return false, nil
	}
	result, lost := r, (*Record)(nil)
	if have != nil {
		result, lost = merge(have.Record, r)
		if result.equal(have.Record) && lost == nil {
			return false, nil
		}
	}
	here := have != nil && !have.Deleted
	place := !result.Deleted && !(here && have.Hash == result.Hash)
	lostRemote := lost != nil && lost.Hash == r.Hash && !(here && have.Hash == r.Hash)
	if (place || lostRemote) && tmp == "" {
		return false, errNeedContent
	}
	if lost != nil {
		switch done, err := s.mergeContent(result, *lost, have.Record, r, tmp); {
		case err != nil:
			return false, err
		case done:
			return true, nil
		}
	}

	if place {
		// A file elsewhere may be a directory here, or the reverse.
		if err := s.clearParents(r.Path); err != nil {
			return false, err
		}
		if st, err := s.disk.Lstat(r.Path); err == nil && st.IsDir() {
			if err := s.refreshTree(r.Path); err != nil {
				return false, err
			}
			if s.hasFiles(r.Path) {
				// Directories win. Keep the file's content aside.
				if err := s.keep(tmp, result); err != nil {
					return false, err
				}
				return true, s.commit(entry{Record: Record{
					Path: r.Path, Deleted: true, Version: s.bump(result.Version), By: s.self,
					Modified: max(s.now().UnixMilli(), result.Modified+1),
				}})
			}
			if err := s.disk.Remove(r.Path); err != nil {
				return false, fmt.Errorf("a folder is in the way: %w", err)
			}
		}
	}
	if lost != nil {
		from := r.Path
		if lostRemote {
			from = tmp
		}
		if err := s.keep(from, *lost); err != nil {
			return false, err
		}
		s.log.Warn("changed separately on two devices, kept both", "path", r.Path, "other", conflictPath(*lost))
	}

	e := entry{Record: result}
	switch {
	case place:
		if err := s.write(line{Next: &result}); err != nil {
			return false, err
		}
		if err := s.install(tmp, r.Path, result.Modified); err != nil {
			return false, err
		}
		st, err := s.disk.Lstat(r.Path)
		if err != nil {
			return false, err
		}
		e.MTime, e.Hashed = st.ModTime().UnixNano(), time.Now().UnixNano()
	case result.Deleted && here:
		if err := s.remove(r.Path); err != nil {
			return false, err
		}
	case here:
		e.MTime, e.Hashed = have.MTime, have.Hashed
	}
	return true, s.commit(e)
}

// download saves r's content to a temporary file and checks it.
func (s *Store) download(ctx context.Context, r Record, fetch Fetch) (string, error) {
	in, err := fetch(ctx, r)
	if err != nil {
		return "", err
	}
	defer in.Close()
	return s.saveTemp(io.LimitReader(in, r.Size+1), r)
}

// saveTemp writes content that must match r to a temporary file.
func (s *Store) saveTemp(in io.Reader, r Record) (name string, err error) {
	name = path.Join(tmpDir, rand.Text())
	f, err := s.disk.Create(name)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			s.disk.Remove(name)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), in)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return "", err
	}
	if n != r.Size || Hash(h.Sum(nil)) != r.Hash {
		return "", fmt.Errorf("%s: %w", r.Path, ErrMismatch)
	}
	return name, nil
}

// install moves a finished temporary file into place.
func (s *Store) install(tmp, p string, modified int64) error {
	t := time.UnixMilli(modified)
	if err := s.disk.SetTime(tmp, t); err != nil {
		return err
	}
	dir := path.Dir(p)
	if _, err := s.disk.Lstat(dir); err != nil {
		if err := s.disk.MkdirAll(dir); err != nil {
			return err
		}
		for d := dir; d != "."; {
			d = path.Dir(d)
			s.disk.SyncDir(d)
		}
	}
	if err := s.disk.Rename(tmp, p); err != nil {
		return err
	}
	// The file must be safely in place before the index says so. Otherwise,
	// after a power cut, the old content would look like a new local change.
	return s.disk.SyncDir(dir)
}

// remove deletes a file and any directories that leaves empty.
func (s *Store) remove(p string) error {
	if err := s.discard(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	dir := path.Dir(p)
	for dir != "." && s.disk.Remove(dir) == nil {
		dir = path.Dir(dir)
	}
	return s.disk.SyncDir(dir)
}

// clearParents moves aside any file that is where p needs a directory.
func (s *Store) clearParents(p string) error {
	for d := path.Dir(p); d != "."; d = path.Dir(d) {
		if err := s.refresh(d, nil); err != nil {
			return err
		}
		e := s.index[d]
		if e == nil || e.Deleted {
			continue
		}
		if err := s.keep(d, e.Record); err != nil {
			return err
		}
		if err := s.disk.Remove(d); err != nil {
			return err
		}
		if err := s.refresh(d, nil); err != nil {
			return err
		}
	}
	return nil
}

// refreshTree records local changes in a directory, and removes any empty
// directories inside it.
func (s *Store) refreshTree(dir string) error {
	var dirs []string
	var look func(dir string) error
	look = func(dir string) error {
		list, err := s.disk.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, d := range list {
			p := path.Join(dir, d.Name())
			switch {
			case d.IsDir():
				dirs = append(dirs, p)
				err = look(p)
			case d.Type().IsRegular() && checkPath(p) == nil:
				err = s.refresh(p, nil)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	err := look(dir)
	for _, d := range slices.Backward(dirs) {
		s.disk.Remove(d) // fails if not empty
	}
	return err
}

func (s *Store) hasFiles(dir string) bool {
	for p, e := range s.index {
		if !e.Deleted && strings.HasPrefix(p, dir+"/") {
			return true
		}
	}
	return false
}

// conflictPath names the copy of a losing version. It depends only on the
// record, so devices that find the same conflict make the same file.
func conflictPath(r Record) string {
	p := strings.TrimPrefix(r.Path, conflicts+"/")
	dir, name := path.Split(p)
	ext := path.Ext(name)
	if ext == name || len(ext) > 16 {
		ext = ""
	}
	base := strings.TrimSuffix(name, ext)
	tag := fmt.Sprintf(" (%s %s %s)", time.UnixMilli(r.Modified).UTC().Format("2006-01-02 150405"),
		hex.EncodeToString(r.By[:3]), hex.EncodeToString(r.Hash[:4]))
	if limit := 255 - len(tag) - len(ext); len(base) > limit {
		base = strings.ToValidUTF8(base[:limit], "")
	}
	full := path.Join(conflicts, dir, base+tag+ext)
	if checkPath(full) != nil { // too long: drop the folders
		full = path.Join(conflicts, base+tag+ext)
	}
	return full
}

// keep copies the content of r, found in the file from, to .conflicts.
func (s *Store) keep(from string, r Record) error {
	to := conflictPath(r)
	if err := s.refresh(to, nil); err != nil {
		return err
	}
	if s.index[to] != nil {
		return nil // already kept, and perhaps since edited or tidied away
	}
	f, err := s.disk.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	tmp, err := s.saveTemp(f, r)
	if err != nil {
		return err
	}
	if err := s.install(tmp, to, r.Modified); err != nil {
		s.disk.Remove(tmp)
		return err
	}
	return s.refresh(to, nil)
}
