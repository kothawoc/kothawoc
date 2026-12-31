package store

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"personalsync/identity"
)

// Skip says what this device leaves out. Other devices do not have to know: it
// has no records of what it leaves out, so it cannot tell them anything wrong.
//
// Files that are here when a folder is left out are removed one by one, when
// another device has said that it has the same version or a newer one. Until
// then they stay, and are offered to others as before.
type Skip struct {
	// Folders are left out with everything in them. What a program puts there
	// stays on this device.
	Folders []string `json:"folders,omitempty"`
	// Files are single ones that are left out in the same way.
	Files []string `json:"files,omitempty"`
	// Except are files and folders that are wanted all the same.
	Except []string `json:"except,omitempty"`
	// Larger is the size in bytes above which files are not fetched. 0 means
	// no limit. Files that are here stay, and new ones made here are synced.
	Larger int64 `json:"larger,omitempty"`
}

func (k Skip) equal(l Skip) bool {
	return k.Larger == l.Larger && slices.Equal(k.Folders, l.Folders) && slices.Equal(k.Files, l.Files) && slices.Equal(k.Except, l.Except)
}

// folder says whether p is in a folder that is left out, or is one. The lost
// versions of its files are part of it.
func (k Skip) folder(p string) bool {
	p = strings.TrimPrefix(p, conflicts+"/")
	return (under(p, k.Folders) || slices.Contains(k.Files, p)) && !under(p, k.Except)
}

func under(p string, list []string) bool {
	return slices.ContainsFunc(list, func(f string) bool { return p == f || strings.HasPrefix(p, f+"/") })
}

// Out says whether a file that is not here is left out.
func (k Skip) Out(p string, size int64) bool { return k.out(p, size) }

// out says whether a file that is not here is left out.
func (k Skip) out(p string, size int64) bool {
	return k.folder(p) || k.Larger > 0 && size > k.Larger && !under(strings.TrimPrefix(p, conflicts+"/"), k.Except)
}

// Skip returns what is left out, and how many files are still here because no
// other device has confirmed that it has them.
func (s *Store) Skip() (k Skip, waiting int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.skip.Folders)+len(s.skip.Files) > 0 {
		for p, e := range s.index {
			if !e.Deleted && s.skip.folder(p) {
				waiting++
			}
		}
	}
	k = s.skip
	k.Folders, k.Files, k.Except = slices.Clone(k.Folders), slices.Clone(k.Files), slices.Clone(k.Except)
	return k, waiting
}

// SetSkip changes what is left out. All devices are then asked for everything
// again, to fetch what is wanted now, or to find out what they have.
func (s *Store) SetSkip(k Skip) error {
	k.Folders, k.Files, k.Except = slices.Clone(k.Folders), slices.Clone(k.Files), slices.Clone(k.Except)
	for i, f := range k.Files {
		f = strings.Trim(f, "/")
		if err := checkPath(f); err != nil {
			return err
		}
		if s.always(f) {
			return fmt.Errorf("%s cannot be left out", f)
		}
		k.Files[i] = f
	}
	slices.Sort(k.Files)
	k.Files = slices.Compact(k.Files)
	for i, f := range k.Folders {
		f = strings.Trim(f, "/")
		if err := checkPath(f); err != nil {
			return err
		}
		if f == conflicts || s.always(f+"/") {
			return fmt.Errorf("%s cannot be left out", f)
		}
		k.Folders[i] = f
	}
	slices.Sort(k.Folders)
	k.Folders = slices.Compact(k.Folders)
	for i, f := range k.Except {
		f = strings.Trim(f, "/")
		if err := checkPath(f); err != nil {
			return err
		}
		k.Except[i] = f
	}
	slices.Sort(k.Except)
	k.Except = slices.Compact(k.Except)
	if k.Larger < 0 {
		return errors.New("the size cannot be negative")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if k.equal(s.skip) {
		return nil
	}
	// The cursors go first: asking for too much again does no harm.
	for id := range s.cursors {
		if err := s.write(line{Peer: &id, Cursor: &Cursor{}}); err != nil {
			return err
		}
		s.cursors[id] = Cursor{}
	}
	var counter identity.ID
	rand.Read(counter[:])
	if err := s.write(line{Counter: &counter}); err != nil {
		return err
	}
	s.counter = counter
	if err := s.write(line{Skip: &k}); err != nil {
		return err
	}
	if err := s.journal.f.Sync(); err != nil {
		return err
	}
	was := s.skip
	s.skip = k
	close(s.reset)
	s.reset = make(chan struct{})
	// Others were told that these files are leaving. Now they count as kept.
	for p, e := range s.index {
		if was.folder(p) && !k.folder(p) {
			if err := s.commit(*e); err != nil {
				return err
			}
		}
	}
	return nil
}

// Session is needed to pull changes from another device. It ends, and another
// one has to be started, when SetSkip changes what is wanted.
type Session struct {
	Cursor Cursor
	Ended  <-chan struct{}
}

func (s *Store) Session(peer identity.ID) Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Session{s.cursors[peer], s.reset}
}

// current says whether nothing has changed since a session began. Call with mu
// held.
func (s *Store) current(x *Session) bool { return x != nil && x.Ended == (<-chan struct{})(s.reset) }

// unwanted says whether a new record from another device is not for here.
func (s *Store) unwanted(have *entry, r Record) bool {
	if have != nil && !have.Deleted {
		return false
	}
	return s.skip.out(r.Path, r.Size) && !s.always(strings.TrimPrefix(r.Path, conflicts+"/"))
}

// drop forgets a file in a folder that is left out, and removes it.
func (s *Store) drop(p string) error {
	// In this order: a file that is gone but still in the index would look like
	// one the user deleted. See also refresh.
	if err := s.write(line{Drop: p}); err != nil {
		return err
	}
	delete(s.index, p)
	if err := s.disk.Remove(p); err != nil && !missing(err) {
		return err
	}
	for dir := path.Dir(p); dir != "." && s.disk.Remove(dir) == nil; {
		dir = path.Dir(dir)
	}
	return nil
}

// skipDir says whether there is nothing to look for in a folder. Call without
// mu held.
func (s *Store) skipDir(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.skip.Folders, p) && !s.hasFiles(p) &&
		!slices.ContainsFunc(s.skip.Except, func(f string) bool { return strings.HasPrefix(f, p+"/") })
}

func (s *Store) ignored(p string) bool { return s.index[p] == nil && s.skip.folder(p) }

// Usage is how much there is in one folder.
type Usage struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// Folders returns the folders at the top, without those that cannot be left out.
func (s *Store) Folders() map[string]Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Usage{}
	for p, e := range s.index {
		top, _, ok := strings.Cut(p, "/")
		if !ok || e.Deleted || top == conflicts || s.always(top+"/") {
			continue
		}
		u := out[top]
		out[top] = Usage{u.Files + 1, u.Bytes + e.Size}
	}
	return out
}

// Item is a file or a folder.
type Item struct {
	Name   string `json:"name"`
	Folder bool   `json:"folder,omitempty"`
	Usage
}

// Left lists what is in a folder, "" for the top, and would be left out by k.
// It is for another device to ask, as that has no records of it.
func (s *Store) Left(dir string, k Skip) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	all := map[string]Item{}
	for p, e := range s.index {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok || e.Deleted || strings.HasPrefix(p, conflicts+"/") || s.always(p) || !k.out(p, e.Size) {
			continue
		}
		name, _, folder := strings.Cut(rest, "/")
		it := all[name]
		all[name] = Item{name, folder, Usage{it.Files + 1, it.Bytes + e.Size}}
	}
	return slices.Collect(maps.Values(all))
}

// LeftAll is Left for all folders at once: files with their whole paths, at most so many.
func (s *Store) LeftAll(k Skip, most int) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Item{}
	for p, e := range s.index {
		if len(out) < most && !e.Deleted && !strings.HasPrefix(p, conflicts+"/") && !s.always(p) && k.out(p, e.Size) {
			out = append(out, Item{p, false, Usage{1, e.Size}})
		}
	}
	return out
}

// Has says whether a file is here.
func (s *Store) Has(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.index[p]
	return e != nil && !e.Deleted
}
