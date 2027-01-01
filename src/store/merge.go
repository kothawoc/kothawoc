package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"math"
	"path"
	"slices"
	"time"

	"kothawoc/disk"
	"kothawoc/identity"
)

const (
	historyDir  = internal + "/history"
	historyKeep = 12      // versions of each file
	historyMax  = 1 << 20 // largest file kept, in bytes
)

func historyName(h Hash) string { return path.Join(historyDir, hex.EncodeToString(h[:])) }

func (s *Store) mergeable(p string) bool {
	return s.merger != nil && s.merger.Handles(p)
}

// remember keeps a copy of a file that can be merged, so that there is a
// shared version to compare with if it is later changed in two places. It is
// only a help: without it the latest change wins and the other is kept aside.
// Call with mu held, while the file still has r's content.
func (s *Store) remember(r Record) {
	if !s.mergeable(r.Path) || r.Size > historyMax {
		return
	}
	if r.Deleted {
		delete(s.history, r.Path) // the content goes at the next start
		return
	}
	name := historyName(r.Hash)
	if _, err := s.disk.Lstat(name); err != nil {
		b, err := disk.ReadFile(s.disk, r.Path)
		if err != nil || sha256.Sum256(b) != r.Hash {
			return
		}
		if err := s.put(name, b); err != nil {
			s.log.Warn("cannot keep history", "err", err)
			return
		}
	}
	if s.write(line{Old: &r}) != nil {
		return
	}
	s.addHistory(r)
}

// addHistory adds a version. When there are too many it thins out the older
// ones, so that a device that was away for a long time still shares one.
func (s *Store) addHistory(r Record) {
	list := append(s.history[r.Path], r)
	if len(list) > historyKeep {
		last := age(r.Version)
		drop, least := 1, math.Inf(1)
		for i := 1; i < len(list)-1; i++ {
			before := age(list[i-1].Version)
			gap := (age(list[i+1].Version) - before) / (last - before + 1)
			if gap < least {
				drop, least = i, gap
			}
		}
		list = slices.Delete(list, drop, drop+1)
	}
	s.history[r.Path] = list
}

func age(v Version) float64 {
	var n uint64
	for _, c := range v {
		n += c
	}
	return float64(n)
}

func (s *Store) put(name string, b []byte) error {
	f, err := s.disk.Create(name)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// pruneHistory drops versions and content that are no longer needed.
func (s *Store) pruneHistory() {
	keep := map[string]bool{}
	for p, list := range s.history {
		if e := s.index[p]; e == nil || e.Deleted {
			delete(s.history, p)
			continue
		}
		for _, r := range list {
			keep[historyName(r.Hash)] = true
		}
	}
	list, err := s.disk.ReadDir(historyDir)
	if err != nil {
		return
	}
	for _, d := range list {
		if n := path.Join(historyDir, d.Name()); !keep[n] {
			s.disk.Remove(n)
		}
	}
}

// base finds the latest version that both a and b were made from.
func (s *Store) base(a, b Record) []byte {
	var best *Record
	for _, r := range s.history[a.Path] {
		if a.Version.includes(r.Version) && b.Version.includes(r.Version) &&
			(best == nil || r.Version.includes(best.Version)) {
			best = &r
		}
	}
	if best == nil {
		return nil
	}
	b2, err := disk.ReadFile(s.disk, historyName(best.Hash))
	if err != nil || sha256.Sum256(b2) != best.Hash {
		return nil
	}
	return b2
}

// mergeContent tries to combine separate changes to one file. If it reports
// false, nothing was done. win and lose are have and got, in order of
// preference; tmp holds got's content.
func (s *Store) mergeContent(win, lose, have, got Record, tmp string) (bool, error) {
	if have.Version.includes(got.Version) && got.Version.includes(have.Version) {
		return false, nil // no telling what either was made from
	}
	if !s.mergeable(got.Path) || have.Size > historyMax || got.Size > historyMax {
		return false, nil
	}
	base := s.base(have, got)
	mine, err := disk.ReadFile(s.disk, have.Path)
	if err != nil {
		return false, err
	}
	theirs, err := disk.ReadFile(s.disk, tmp)
	if err != nil {
		return false, err
	}
	a, b := mine, theirs
	if win.Hash == got.Hash {
		a, b = theirs, mine
	}
	if sha256.Sum256(mine) != have.Hash || sha256.Sum256(theirs) != got.Hash {
		return false, fmt.Errorf("%s: %w", got.Path, errBusy)
	}
	merged, exact, err := s.merger.Merge(got.Path, base, a, b)
	if err != nil {
		s.log.Info("cannot merge", "path", got.Path, "reason", err)
		return false, nil
	}
	if !exact {
		from := have.Path
		if lose.Hash == got.Hash {
			from = tmp
		}
		if err := s.keep(from, lose); err != nil {
			return false, err
		}
		s.log.Warn("changed separately on two devices, merged, but some details clashed", "path", got.Path, "other", conflictPath(lose))
	} else {
		s.log.Info("merged separate changes", "path", got.Path)
	}
	// This counts as a change by this device. If another device merges the same
	// two versions it gets the same content, which is not a conflict.
	r := Record{
		Path: got.Path, Hash: sha256.Sum256(merged), Size: int64(len(merged)), By: s.self,
		Version: s.bump(join(have.Version, got.Version)), Modified: max(have.Modified, got.Modified) + 1,
	}
	if r.Hash == have.Hash {
		e := *s.index[got.Path]
		e.Record = r
		return true, s.commit(e)
	}
	name, err := s.saveTemp(bytes.NewReader(merged), r)
	if err != nil {
		return false, err
	}
	return true, s.replace(name, r)
}

// replace installs a finished temporary file and records it.
func (s *Store) replace(tmp string, r Record) error {
	err := s.write(line{Next: &r})
	if err == nil {
		err = s.install(tmp, r.Path, r.Modified)
	}
	if err != nil {
		s.disk.Remove(tmp)
		return err
	}
	st, err := s.disk.Lstat(r.Path)
	if err != nil {
		return err
	}
	return s.commit(entry{Record: r, MTime: st.ModTime().UnixNano(), Hashed: time.Now().UnixNano()})
}

// List returns the files below a folder, in order.
func (s *Store) List(dir string) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Record
	for p, e := range s.index {
		if !e.Deleted && len(p) > len(dir) && p[:len(dir)] == dir && p[len(dir)] == '/' {
			out = append(out, e.Record)
		}
	}
	slices.SortFunc(out, func(a, b Record) int { return bytes.Compare([]byte(a.Path), []byte(b.Path)) })
	return out
}

// Stat returns a file's record as last seen, without looking at the file. It
// reports false if there is no such file.
func (s *Store) Stat(p string) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.index[p]; e != nil && !e.Deleted {
		return e.Record, true
	}
	return Record{}, false
}

// Read returns a file and its record, which match. The error is
// fs.ErrNotExist if there is no such file.
func (s *Store) Read(p string) ([]byte, Record, error) {
	if err := checkPath(p); err != nil {
		return nil, Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(p, nil); err != nil {
		return nil, Record{}, err
	}
	e := s.index[p]
	if e == nil || e.Deleted {
		return nil, Record{}, fs.ErrNotExist
	}
	b, err := disk.ReadFile(s.disk, p)
	if err != nil {
		return nil, Record{}, err
	}
	if sha256.Sum256(b) != e.Hash {
		return nil, Record{}, errBusy
	}
	return b, e.Record, nil
}

// Write replaces or creates a file. allow, if not nil, is given the current
// record, or nil if there is none, and can refuse by returning an error.
// Nothing can change the file in between.
func (s *Store) Write(p string, b []byte, allow func(*Record) error) (Record, error) {
	if err := checkPath(p); err != nil {
		return Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.prepare(p, allow)
	if err != nil {
		return Record{}, err
	}
	return s.overwrite(p, b, cur)
}

// Amend writes b, which was made from the version with the content seen. What changed
// since then is combined with it. If a detail was changed in both, b counts, and
// the present version is kept aside. The error is ErrNewer if that is not possible.
func (s *Store) Amend(p string, b []byte, seen Hash) (Record, error) {
	if err := checkPath(p); err != nil {
		return Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.prepare(p, nil)
	if err != nil {
		return Record{}, err
	}
	if cur == nil || !s.mergeable(p) || cur.Size > historyMax || len(b) > historyMax ||
		!slices.ContainsFunc(s.history[p], func(r Record) bool { return r.Hash == seen }) {
		return Record{}, ErrNewer
	}
	base, err := disk.ReadFile(s.disk, historyName(seen))
	if err != nil || sha256.Sum256(base) != seen {
		return Record{}, ErrNewer
	}
	here, err := disk.ReadFile(s.disk, p)
	if err != nil {
		return Record{}, err
	}
	if sha256.Sum256(here) != cur.Hash {
		return Record{}, errBusy
	}
	merged, exact, err := s.merger.Merge(p, base, b, here)
	if err != nil {
		s.log.Info("cannot merge", "path", p, "reason", err)
		return Record{}, ErrNewer
	}
	if !exact {
		if err := s.keep(p, *cur); err != nil {
			return Record{}, err
		}
	}
	s.log.Info("combined a change to an older version", "path", p, "clash", !exact)
	return s.overwrite(p, merged, cur)
}

func (s *Store) overwrite(p string, b []byte, cur *Record) (Record, error) {
	r := Record{Path: p, Hash: sha256.Sum256(b), Size: int64(len(b)), By: s.self, Modified: s.now().UnixMilli()}
	var old Version
	if e := s.index[p]; e != nil {
		if cur != nil && cur.Hash == r.Hash {
			return *cur, nil
		}
		old, r.Modified = e.Version, max(r.Modified, e.Modified+1)
	}
	r.Version = s.bump(old)
	if err := s.clearParents(p); err != nil {
		return Record{}, err
	}
	tmp, err := s.saveTemp(bytes.NewReader(b), r)
	if err != nil {
		return Record{}, err
	}
	s.tryKeepVersion(p)
	return r, s.replace(tmp, r)
}

// origin stands for "no device in particular" in versions. It is not a usable
// key.
var origin = identity.ID(sha256.Sum256([]byte("kothawoc: the same on every device")))

// Imported reports whether the file is as Import left it, unchanged since.
func (r Record) Imported() bool { return len(r.Version) == 1 && r.Version[origin] == 1 }

// Known reports whether there is, or ever was, a file at p.
func (s *Store) Known(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.index[p] != nil
}

// Import creates a file that other devices may create too, from the same
// outside source. If they do so with the same content and time, it is the same
// version, not a separate change. So whatever any device did with the file
// since, such as deleting it, counts as newer. Import does nothing and reports
// false if the file is or was already known.
func (s *Store) Import(p string, b []byte, modified time.Time) (bool, error) {
	if err := checkPath(p); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.prepare(p, nil); err != nil || s.index[p] != nil {
		return false, err
	}
	r := Record{
		Path: p, Hash: sha256.Sum256(b), Size: int64(len(b)),
		By: origin, Version: Version{origin: 1}, Modified: modified.UnixMilli(),
	}
	if err := s.clearParents(p); err != nil {
		return false, err
	}
	tmp, err := s.saveTemp(bytes.NewReader(b), r)
	if err != nil {
		return false, err
	}
	return true, s.replace(tmp, r)
}

// Remove deletes a file. allow works as in Write.
func (s *Store) Remove(p string, allow func(*Record) error) error {
	if err := checkPath(p); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.prepare(p, allow)
	if err != nil {
		return err
	}
	if cur == nil {
		return fs.ErrNotExist
	}
	if err := s.remove(p); err != nil {
		return err
	}
	return s.refresh(p, nil)
}

func (s *Store) prepare(p string, allow func(*Record) error) (*Record, error) {
	if err := s.present(); err != nil {
		return nil, err
	}
	if err := s.refresh(p, nil); err != nil {
		return nil, err
	}
	var cur *Record
	if e := s.index[p]; e != nil && !e.Deleted {
		r := e.Record
		cur = &r
	}
	if allow != nil {
		return cur, allow(cur)
	}
	return cur, nil
}
