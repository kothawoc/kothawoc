package store

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"slices"

	"personalsync/disk"
)

// Files that come from somebody else's device, such as a calendar that a friend
// shares. Their versions count by the time that the owner gives, so all of the
// user's devices that fetch the same one have the same version. What the user
// changes in them has another device as its author, until the owner has it.

// Theirs says whether this is as the owner has it, and not changed here.
func (r Record) Theirs() bool { return r.By == origin }

// Seen is the owner's time of the version that this one was made from, or 0.
func (r Record) Seen() int64 { return int64(r.Version[origin]) }

// Follows says whether v was made from the version of old, or is the same.
func (v Version) Follows(old Version) bool { return v.includes(old) }

// Last returns what is known about a file, also if it was deleted.
func (s *Store) Last(p string) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.index[p]; e != nil {
		return e.Record, true
	}
	return Record{}, false
}

// Records is List with the deleted ones.
func (s *Store) Records(dir string) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Record
	for p, e := range s.index {
		if len(p) > len(dir) && p[:len(dir)] == dir && p[len(dir)] == '/' {
			out = append(out, e.Record)
		}
	}
	slices.SortFunc(out, func(a, b Record) int { return bytes.Compare([]byte(a.Path), []byte(b.Path)) })
	return out
}

// Take stores the owner's version of a file. One that the user has changed stays,
// unless it is still what sent says, which the owner has now taken in. An older
// version than the one here does nothing.
func (s *Store) Take(p string, b []byte, modified int64, sent *Record) error {
	return s.take(p, Record{Path: p, Hash: sha256.Sum256(b), Size: int64(len(b))}, b, modified, sent)
}

// TakeGone does the same for a file that the owner has deleted.
func (s *Store) TakeGone(p string, modified int64, sent *Record) error {
	return s.take(p, Record{Path: p, Deleted: true}, nil, modified, sent)
}

func (s *Store) take(p string, r Record, b []byte, modified int64, sent *Record) error {
	if err := checkPath(p); err != nil {
		return err
	}
	if modified <= 0 {
		return errors.New("no time")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.prepare(p, nil); err != nil {
		return err
	}
	have := s.index[p]
	if have == nil && r.Deleted {
		return nil
	}
	r.By, r.Version, r.Modified = origin, Version{origin: uint64(modified)}, modified
	if have != nil {
		mine := !have.Theirs()
		if mine && (sent == nil || have.Modified != sent.Modified || have.Hash != sent.Hash || have.Deleted != sent.Deleted) {
			return nil
		}
		same := have.Deleted == r.Deleted && have.Hash == r.Hash
		if have.Seen() > modified || have.Seen() == modified && same && !mine {
			return nil
		}
		r.Version = join(have.Version, r.Version)
		if have.Seen() == modified {
			r.Version = s.bump(r.Version) // it was changed here, and that is taken back
		}
		r.Modified = max(modified, have.Modified+1)
		if same {
			e := *have
			e.Record = r
			return s.commit(e)
		}
	}
	if r.Deleted {
		if err := s.remove(p); err != nil {
			return err
		}
		return s.commit(entry{Record: r})
	}
	if err := s.clearParents(p); err != nil {
		return err
	}
	tmp, err := s.saveTemp(bytes.NewReader(b), r)
	if err != nil {
		return err
	}
	return s.replace(tmp, r)
}

// Settle gives up what the user has changed in a file: the owner's version may
// replace it.
func (s *Store) Settle(p string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.prepare(p, nil); err != nil {
		return err
	}
	have := s.index[p]
	if have == nil || have.Theirs() {
		return nil
	}
	e := *have
	e.By, e.Version, e.Modified = origin, s.bump(have.Version), have.Modified+1
	return s.commit(e)
}

// ErrNewer is returned by Combine if a file is not deleted because it was
// changed since.
var ErrNewer = errors.New("it was changed since")

// Combine takes in what somebody else has done to a file here, who last saw the
// version of the time seen. It combines that with what was done here since. b is
// nil to delete the file.
func (s *Store) Combine(p string, seen int64, b []byte) (Record, error) {
	if err := checkPath(p); err != nil {
		return Record{}, err
	}
	s.mu.Lock()
	cur, err := s.prepare(p, nil)
	if err != nil {
		s.mu.Unlock()
		return Record{}, err
	}
	var last Record
	if e := s.index[p]; e != nil {
		last = e.Record
	}
	if b == nil {
		s.mu.Unlock()
		if cur == nil {
			return last, nil
		}
		err := s.Remove(p, func(now *Record) error {
			if now != nil && now.Modified != seen {
				return ErrNewer
			}
			return nil
		})
		last, _ = s.Last(p)
		return last, err
	}
	if cur != nil && cur.Modified != seen && cur.Hash != Hash(sha256.Sum256(b)) {
		if b, err = s.combine(*cur, seen, b); err != nil {
			s.mu.Unlock()
			return Record{}, err
		}
	}
	s.mu.Unlock()
	return s.Write(p, b, func(now *Record) error {
		if (now == nil) != (cur == nil) || now != nil && now.Hash != cur.Hash {
			return errBusy // changed just now
		}
		return nil
	})
}

// combine merges b with the current file. If that is not possible, b counts and
// the current one is kept aside.
func (s *Store) combine(cur Record, seen int64, b []byte) ([]byte, error) {
	if s.mergeable(cur.Path) && cur.Size <= historyMax && len(b) <= historyMax {
		var base []byte
		for _, r := range s.history[cur.Path] {
			if r.Modified == seen && seen > 0 {
				if x, err := disk.ReadFile(s.disk, historyName(r.Hash)); err == nil && sha256.Sum256(x) == r.Hash {
					base = x
				}
			}
		}
		here, err := disk.ReadFile(s.disk, cur.Path)
		if err != nil {
			return nil, err
		}
		if merged, exact, err := s.merger.Merge(cur.Path, base, b, here); err == nil {
			if !exact {
				err = s.keep(cur.Path, cur)
			}
			return merged, err
		}
	}
	return b, s.keep(cur.Path, cur)
}

// Aside keeps the present version of a file in .conflicts, before it is replaced by
// one that does not have all of it.
func (s *Store) Aside(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.prepare(r.Path, nil)
	if err != nil {
		return err
	}
	if cur == nil || cur.Hash != r.Hash {
		return nil // whoever replaces it will notice
	}
	return s.keep(r.Path, *cur)
}
