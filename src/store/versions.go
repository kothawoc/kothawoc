package store

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A file that is replaced, by what another device sends or by Write, is copied to
// versionDir first, if Options.Trash has a place for its kind. A change that
// another program makes to the file itself is only noticed afterwards, so it is
// the other devices that have the version before.
const (
	versionDir   = internal + "/versions"
	versionEvery = 10 * time.Minute // for files that are saved all the time
	mostVersions = 20               // of one file
	mostVersion  = 100 << 20        // bytes
)

// Older is a version of a file that was replaced at Time.
type Older struct {
	Path string    `json:"path"`
	Size int64     `json:"size"`
	Time time.Time `json:"time"`
}

func versionName(p string) string { return path.Base(keptPath(p)) + "-" }

// versionTime takes the name of a file in versionDir apart.
func versionTime(name string) (of string, at time.Time, ok bool) {
	i := strings.LastIndexByte(name, '-')
	ms, err := strconv.ParseInt(name[i+1:], 10, 64)
	return name[:i+1], time.UnixMilli(ms), i > 0 && err == nil
}

// keepVersion copies p as it is now, unless that was done just before or now says
// that it matters. If it fails, the change goes on all the same.
func (s *Store) keepVersion(p string, now bool) error {
	if s.trash == nil || !s.trash(p) {
		return nil
	}
	if s.versions == nil {
		s.versions = map[string]time.Time{}
		list, _ := s.disk.ReadDir(versionDir)
		for _, e := range list {
			if of, at, ok := versionTime(e.Name()); ok && at.After(s.versions[of]) {
				s.versions[of] = at
			}
		}
	}
	of, at := versionName(p), s.now()
	last := s.versions[of]
	if !now && at.Sub(last) < versionEvery && !at.Before(last) {
		return nil
	}
	if !at.After(last) { // the clock was put back, or it is the same moment
		at = last.Add(time.Millisecond)
	}
	st, err := s.disk.Lstat(p)
	if missing(err) || err == nil && !st.Mode().IsRegular() {
		return nil
	}
	if err != nil {
		return err
	}
	if room := s.trashRoom(); st.Size() > mostVersion || room >= 0 && st.Size() > room {
		if now {
			return errors.New("there is no room to keep the file as it is now")
		}
		return nil
	}
	if err := s.disk.MkdirAll(versionDir); err != nil {
		return err
	}
	in, err := s.disk.Open(p)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := tempName()
	out, err := s.disk.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Close()); err == nil {
		name := path.Join(versionDir, of+strconv.FormatInt(at.UnixMilli(), 10))
		if err = s.disk.SetTime(tmp, at); err == nil {
			err = s.disk.Rename(tmp, name)
		}
	}
	if err != nil {
		s.disk.Remove(tmp)
		return err
	}
	s.versions[of] = at
	s.pruned = time.Time{}
	return nil
}

func (s *Store) tryKeepVersion(p string) {
	if err := s.keepVersion(p, false); err != nil {
		s.log.Warn("cannot keep the version before", "path", p, "err", err)
	}
}

// Versions lists the earlier versions that are here. The latest is first.
func (s *Store) Versions() []Older {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, _ := s.disk.ReadDir(versionDir)
	if len(list) == 0 {
		return nil
	}
	paths := map[string]string{}
	for p := range s.index {
		if s.trash != nil && s.trash(p) {
			paths[versionName(p)] = p
		}
	}
	var out []Older
	for _, e := range list {
		of, at, ok := versionTime(e.Name())
		if p := paths[of]; ok && p != "" {
			if i, err := e.Info(); err == nil {
				out = append(out, Older{p, i.Size(), at})
			}
		}
	}
	slices.SortFunc(out, func(a, b Older) int { return cmp.Or(b.Time.Compare(a.Time), cmp.Compare(a.Path, b.Path)) })
	return out
}

// RestoreVersion makes a file what it was before it was replaced at a time that
// Versions gave, on all devices. What it is now becomes an earlier version.
func (s *Store) RestoreVersion(p string, at time.Time) error {
	if err := checkPath(p); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name := path.Join(versionDir, versionName(p)+strconv.FormatInt(at.UnixMilli(), 10))
	size, hash, err := s.sum(name)
	if missing(err) {
		return ErrGone
	}
	if err != nil {
		return err
	}
	if _, err := s.prepare(p, nil); err != nil {
		return err
	}
	e := s.index[p]
	if e == nil {
		return fmt.Errorf("%s is not known", p)
	}
	if !e.Deleted && e.Hash == hash {
		return nil
	}
	if err := s.clearParents(p); err != nil {
		return err
	}
	if err := s.keepVersion(p, true); err != nil {
		return err
	}
	in, err := s.disk.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	r := Record{Path: p, Hash: hash, Size: size, By: s.self, Version: s.bump(e.Version), Modified: max(s.now().UnixMilli(), e.Modified+1)}
	tmp, err := s.saveTemp(in, r)
	if err != nil {
		return err
	}
	return s.replace(tmp, r)
}

func (s *Store) sum(name string) (int64, Hash, error) {
	f, err := s.disk.Open(name)
	if err != nil {
		return 0, Hash{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return n, Hash(h.Sum(nil)), err
}
