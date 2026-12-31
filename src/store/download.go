package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"personalsync/disk"
)

// Unfinished is the folder for files that are not complete.
const Unfinished = tmpDir

const (
	partPrefix = "part-"
	// resumable is the size from which an interrupted download is kept.
	resumable = 1 << 20
	partsFor  = 7 * 24 * time.Hour
)

// ErrFull means that a download would leave too little space.
var ErrFull = errors.New("not enough space on this device")

// Reserve is the space that large downloads leave free, so that mail and other
// small things still work.
const Reserve = 200 << 20

// room claims space for a large download, until done is called.
func (s *Store) room(size int64) (done func(), err error) {
	if s.free == nil || size < resumable {
		return func() {}, nil
	}
	free, err := s.free()
	s.partMu.Lock()
	defer s.partMu.Unlock()
	// Counts twice what others have received by now, which only errs on the
	// safe side for a while.
	if err == nil && free-s.expected-size < Reserve {
		return nil, ErrFull
	}
	s.expected += size
	return func() {
		s.partMu.Lock()
		defer s.partMu.Unlock()
		s.expected -= size
	}, nil
}

func tempName() string { return path.Join(tmpDir, rand.Text()) }

// partName is where r's content is downloaded to. It is the same after a
// restart, and from whichever device the content comes.
func partName(r Record) string {
	p := sha256.Sum256([]byte(r.Path))
	return path.Join(tmpDir, partPrefix+hex.EncodeToString(p[:8])+"-"+hex.EncodeToString(r.Hash[:]))
}

// claim reserves a part for one download at a time.
func (s *Store) claim(name string) bool {
	s.partMu.Lock()
	defer s.partMu.Unlock()
	if s.parts[name] {
		return false
	}
	s.parts[name] = true
	return true
}

func (s *Store) release(name string) {
	s.partMu.Lock()
	defer s.partMu.Unlock()
	delete(s.parts, name)
}

// prune removes what is left in the temporary folder, except parts that may
// still be of use: recent ones, of content that is not replaced by that of r.
func (s *Store) prune(r *Record) error {
	list, err := s.disk.ReadDir(tmpDir)
	if err != nil && r == nil { // such as for a name that is not encrypted
		return errors.Join(s.disk.RemoveAll(tmpDir), s.disk.MkdirAll(tmpDir))
	}
	if err != nil {
		return err
	}
	replaced := ""
	if r != nil {
		replaced, _, _ = strings.Cut(strings.TrimPrefix(path.Base(partName(*r)), partPrefix), "-")
	}
	for _, d := range list {
		name := path.Join(tmpDir, d.Name())
		rest, part := strings.CutPrefix(d.Name(), partPrefix)
		if !part {
			if r == nil { // or it may be in use
				s.disk.RemoveAll(name)
			}
			continue
		}
		file, _, _ := strings.Cut(rest, "-")
		i, err := d.Info()
		if err == nil && file != replaced && time.Since(i.ModTime()) < partsFor {
			continue
		}
		if s.claim(name) {
			s.disk.Remove(name)
			s.release(name)
		}
	}
	return nil
}

// reader remembers whether reading failed, as opposed to writing.
type reader struct {
	io.Reader
	err error
}

func (r *reader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if err != nil {
		r.err = err
	}
	return n, err
}

// download saves r's content to a temporary file and checks it. If a large one
// is interrupted, the next call goes on from there. The caller must remove
// and release the file.
func (s *Store) download(ctx context.Context, r Record, fetch Fetch) (name string, err error) {
	name = tempName()
	part := false
	if r.Size >= resumable {
		if p := partName(r); s.claim(p) {
			name, part = p, true
			s.prune(&r)
		}
	}
	keep := false
	var f disk.File
	defer func() {
		if f != nil {
			err = errors.Join(err, f.Close())
		}
		if err != nil {
			if !part || !keep {
				s.disk.Remove(name)
			}
			s.release(name)
			name = ""
		}
	}()

	h := sha256.New()
	var have int64
	if part {
		if f, have, err = s.disk.Continue(name, h); err != nil || have > r.Size {
			if f != nil {
				f.Close()
			}
			f, have = nil, 0
			h.Reset()
		}
	}
	if have < r.Size || f == nil {
		done, err := s.room(r.Size - have)
		if err != nil {
			keep = true
			return name, err
		}
		defer done()
		body, err := fetch(ctx, r, have)
		if err != nil {
			keep = !errors.Is(err, ErrGone)
			return name, err
		}
		defer body.Close()
		if f == nil {
			if f, err = s.disk.Create(name); err != nil {
				return name, err
			}
		} else {
			s.log.Info("going on with a file", "path", r.Path, "from", have, "of", r.Size)
		}
		in := &reader{Reader: io.LimitReader(body, r.Size+1-have)}
		n, err := io.Copy(io.MultiWriter(f, h), in)
		have += n
		if err != nil {
			keep = in.err != nil // not if the disk is full
			return name, err
		}
	}
	if err := f.Sync(); err != nil {
		return name, err
	}
	if have != r.Size || Hash(h.Sum(nil)) != r.Hash {
		keep = have < r.Size
		return name, fmt.Errorf("%s: %w", r.Path, ErrMismatch)
	}
	return name, nil
}
