package store

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"

	"personalsync/disk"
	"personalsync/identity"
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
	Old    *Record      `json:"old,omitempty"` // for merging, with its content in the history folder
	Clean  bool         `json:"clean,omitempty"`
	// Next is written just before a file is put in place, and Entry just after.
	Next    *Record      `json:"next,omitempty"`
	Skip    *Skip        `json:"skip,omitempty"`
	Counter *identity.ID `json:"counter,omitempty"` // see Store.counter
	Drop    string       `json:"drop,omitempty"`    // path of an entry to forget, see Skip
}

const indexFile = "index"

// journal is the index on disk: JSON lines, added to as things change. It can
// lose its last lines in a crash. The next scan then sees those files as
// changed, which is safe, unless a Next line explains them. As sequence numbers would then be reused, the epoch
// changes unless the last line says that the index was closed properly.
type journal struct {
	disk  disk.FS
	f     disk.File
	lines int
	seal  disk.Lines
	torn  bool // the last line is not complete
}

// loadJournal reads the index. A line damaged by a crash is skipped.
func (s *Store) loadJournal(next map[string]Record) error {
	b, err := disk.ReadFile(s.journal.disk, indexFile)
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
		if raw, err = s.journal.seal.Open(bytes.TrimSuffix(raw, []byte("\n"))); err != nil || json.Unmarshal(raw, &l) != nil {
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
			delete(next, l.Entry.Path)
		case l.Next != nil && l.Next.check() == nil:
			next[l.Next.Path] = *l.Next
		case l.Old != nil && l.Old.check() == nil:
			s.addHistory(*l.Old)
		case l.Skip != nil:
			s.skip = *l.Skip
		case l.Counter != nil:
			s.counter = *l.Counter
		case l.Drop != "":
			delete(s.index, l.Drop)
			delete(next, l.Drop)
		case l.Peer != nil && l.Cursor != nil:
			s.cursors[*l.Peer] = *l.Cursor
		}
	}
	return nil
}

// finish records files that were put in place just before a crash. Otherwise
// they would look like changes made on this device, and could win over newer
// ones from others.
func (s *Store) finish(next map[string]Record) (done []Record) {
	for p, r := range next {
		h, err := s.hashFile(p)
		if err != nil || h.hash != r.Hash {
			continue // not in place yet, or changed since
		}
		s.seq++
		s.index[p] = &entry{Record: r, Seq: s.seq, MTime: h.info.ModTime().UnixNano(), Hashed: h.at.UnixNano()}
		done = append(done, r)
	}
	return done
}

// compact rewrites the journal with only current information.
func (s *Store) compact() error {
	if s.epoch == "" {
		s.epoch = rand.Text()
	}
	var buf bytes.Buffer
	lines := 0
	var bad error
	add := func(l line) {
		b, err := s.journal.encode(l)
		bad = errors.Join(bad, err)
		buf.Write(b)
		lines++
	}
	add(line{Epoch: s.epoch})
	if !s.skip.equal(Skip{}) {
		add(line{Skip: &s.skip})
	}
	if s.counter != (identity.ID{}) {
		add(line{Counter: &s.counter})
	}
	for _, e := range s.index {
		add(line{Entry: e})
	}
	s.pruneHistory()
	for _, list := range s.history {
		for _, r := range list {
			add(line{Old: &r})
		}
	}
	for id, c := range s.cursors {
		add(line{Peer: &id, Cursor: &c})
	}
	if bad != nil {
		return bad
	}
	const tmp = indexFile + ".new"
	f, err := s.journal.disk.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(buf.Bytes())
	if err = errors.Join(err, f.Sync()); err == nil {
		err = s.journal.disk.Rename(tmp, indexFile)
	}
	if err != nil {
		f.Close()
		return err
	}
	s.journal.disk.SyncDir(".")
	if s.journal.f != nil {
		s.journal.f.Close()
	}
	s.journal.f, s.journal.lines, s.journal.torn = f, lines, false
	return nil
}

func (j *journal) encode(l line) ([]byte, error) {
	b, err := json.Marshal(l)
	if err == nil {
		b, err = j.seal.Seal(b)
	}
	return append(b, '\n'), err
}

func (s *Store) write(l line) error {
	if s.closed {
		return errors.New("store is closed")
	}
	b, err := s.journal.encode(l)
	if err != nil {
		return err
	}
	if s.journal.torn {
		b = append([]byte("\n"), b...)
	}
	if _, err := s.journal.f.Write(b); err != nil {
		// A partial line would spoil the next one. If the disk is full, this
		// fails too.
		s.journal.torn = true
		return errors.Join(err, s.compact())
	}
	s.journal.torn = false
	s.journal.lines++
	if l.Next == nil && s.journal.lines > 10000+8*(len(s.index)+len(s.cursors)) {
		return s.compact()
	}
	return nil
}
