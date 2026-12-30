package store

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"selfgroup/identity"
)

// entry is a tracked file. Seq rises each time any record changes, so another
// device can ask for what is new. The rest saves hashing unchanged files.
type entry struct {
	Record
	Seq uint64 `json:"seq"`

	MTime  int64 `json:"mtime,omitempty"`  // nanoseconds
	Hashed int64 `json:"hashed,omitempty"` // when, in nanoseconds
}

// Cursor is how far through another device's records we are. Epoch changes if
// that device starts a new index, which makes old positions meaningless.
type Cursor struct {
	Epoch string `json:"epoch"`
	Seq   uint64 `json:"seq"`
}

// line is one line of the journal. The last line about a thing counts.
type line struct {
	Epoch  string       `json:"epoch,omitempty"`
	Entry  *entry       `json:"entry,omitempty"`
	Peer   *identity.ID `json:"peer,omitempty"`
	Cursor *Cursor      `json:"cursor,omitempty"`
	Clean  bool         `json:"clean,omitempty"`
}

// journal is the index on disk: JSON lines, added to as things change. It can
// lose its last lines in a crash. The next scan then sees those files as
// changed, which is safe. As sequence numbers would then be reused, the epoch
// changes unless the last line says that the index was closed properly.
type journal struct {
	path  string
	f     *os.File
	lines int
}

// loadJournal reads the index. A line damaged by a crash is skipped.
func (s *Store) loadJournal() error {
	b, err := os.ReadFile(s.journal.path)
	if err != nil {
		return err
	}
	clean := false
	defer func() {
		if !clean {
			s.epoch = "" // compact picks a new one
		}
	}()
	r := bufio.NewReader(bytes.NewReader(b))
	for {
		raw, err := r.ReadBytes('\n')
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return err
			}
			if len(raw) > 0 {
				clean = false
			}
			break // an incomplete last line is dropped
		}
		var l line
		clean = false
		if json.Unmarshal(raw, &l) != nil {
			s.log.Warn("skipping damaged index line")
			continue
		}
		clean = l.Clean
		switch {
		case l.Epoch != "":
			s.epoch = l.Epoch
		case l.Entry != nil && l.Entry.check() == nil:
			s.index[l.Entry.Path] = l.Entry
			s.seq = max(s.seq, l.Entry.Seq)
		case l.Peer != nil && l.Cursor != nil:
			s.cursors[*l.Peer] = *l.Cursor
		}
	}
	return nil
}

// compact rewrites the journal with only current information.
func (s *Store) compact() error {
	if s.epoch == "" {
		s.epoch = rand.Text()
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.Encode(line{Epoch: s.epoch})
	lines := 1
	for _, e := range s.index {
		enc.Encode(line{Entry: e})
		lines++
	}
	for id, c := range s.cursors {
		enc.Encode(line{Peer: &id, Cursor: &c})
		lines++
	}
	tmp := s.journal.path + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(buf.Bytes())
	if err = errors.Join(err, f.Sync()); err == nil {
		err = os.Rename(tmp, s.journal.path)
	}
	if err != nil {
		f.Close()
		return err
	}
	syncDir(os.Open, filepath.Dir(s.journal.path))
	if s.journal.f != nil {
		s.journal.f.Close()
	}
	s.journal.f, s.journal.lines = f, lines
	return nil
}

func (s *Store) write(l line) error {
	if s.closed {
		return errors.New("store is closed")
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if _, err := s.journal.f.Write(append(b, '\n')); err != nil {
		// A partial line would spoil the next one.
		return errors.Join(err, s.compact())
	}
	s.journal.lines++
	if s.journal.lines > 10000+4*(len(s.index)+len(s.cursors)) {
		return s.compact()
	}
	return nil
}

// syncDir makes a rename or removal in dir survive a power cut, where the
// system supports that.
func syncDir(open func(string) (*os.File, error), dir string) error {
	d, err := open(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer d.Close()
	d.Sync() // not supported everywhere
	return nil
}
