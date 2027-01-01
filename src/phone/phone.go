// Package phone keeps Android's own calendar and contacts the same as the
// files in the store, so that every app on the phone can use them.
//
// Android has them in tables of other processes. System is the way there, with
// nothing in it but queries and changes, so that all decisions are made here
// and can be tested anywhere. Rows that apps change get a mark, "dirty" or
// "deleted". A row that is just gone is not taken for a deletion: Android
// empties the tables when the account is removed, and that must not delete
// anything elsewhere.
package phone

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"personalsync/disk"
	"personalsync/pim"
	"personalsync/store"
)

// A Row has values by column. Empty is the same as missing.
type Row map[string]string

// An Op changes rows of one table.
type Op struct {
	Do     string `json:"do"` // insert, update or delete
	URI    string `json:"uri"`
	Values Row    `json:"values,omitempty"`
	// Back has columns that get the id of the row that an earlier Op, given by
	// its place in the list, has inserted.
	Back  map[string]int `json:"back,omitempty"`
	Where string         `json:"where,omitempty"`
	Args  []string       `json:"args,omitempty"`
	// Expect makes all fail if a different number of rows is changed.
	Expect int `json:"expect,omitempty"`
	// Empty has columns to be set to empty text. Elsewhere empty means NULL, which
	// some apps cannot read.
	Empty []string `json:"empty,omitempty"`
	// Photo goes to column data15, made smaller if needed.
	Photo []byte `json:"photo,omitempty"`
}

// Info is about the phone.
type Info struct {
	Allowed bool   `json:"allowed"` // to use calendar and contacts
	Zone    string `json:"zone"`    // such as Europe/London
	Account string `json:"account"` // what the rows belong to
	Type    string `json:"type"`
}

// System is Android.
type System interface {
	// Open makes the account if there is none.
	Open() (Info, error)
	Query(uri string, columns []string, where string, args []string) ([]Row, error)
	// Apply does all or nothing, and returns the ids of inserted rows.
	Apply(authority string, ops []Op) ([]string, error)
	// Photo returns a contact's picture in full size.
	Photo(contact string) ([]byte, error)
	// Close removes the account and all rows.
	Close() error
}

// version is a part of what is remembered of a row. When the mapping changes,
// so does this, and all rows are written again.
const version = "5:"

// Sync does the work.
type Sync struct {
	Store  *store.Store
	System System
	// Copies has the files as they were when the phone last got them.
	Copies disk.FS
	Log    *slog.Logger
	// Report, if set, is told about a problem, or "" when there is none.
	Report func(problem string)
	// Own, if set, returns what knows the user's mail addresses.
	Own func() func(address string) bool
	// Answered, if set, is told when the user has answered an invitation.
	Answered func(Answer)

	info   Info
	zone   *time.Location
	used   map[string]bool // copies
	bad    map[string]store.Hash
	groups groupTable
	own    func(address string) bool
	mu     sync.Mutex
}

// ErrNotAllowed means that the user has to permit it.
var ErrNotAllowed = errors.New("Android does not let PersonalSync use the calendar and contacts yet")

// Run keeps both the same until ctx ends. Each value from kick makes it look at
// the phone.
func (s *Sync) Run(ctx context.Context, kick <-chan struct{}) {
	last := "never"
	for ctx.Err() == nil {
		changed := s.Store.Changed()
		err := s.Once()
		problem := ""
		if err != nil {
			problem = err.Error()
		}
		if problem != last {
			if last = problem; err != nil {
				s.Log.Warn("phone's calendar and contacts", "err", err)
			}
			if s.Report != nil {
				s.Report(problem)
			}
		}
		again := 15 * time.Minute
		if err != nil {
			again = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-kick:
		case <-time.After(again):
		}
		// More often follows, and an app may write in several steps.
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
		select {
		case <-kick:
		default:
		}
	}
}

// Once makes both the same now.
func (s *Sync) Once() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	info, err := s.System.Open()
	if err != nil {
		return err
	}
	if !info.Allowed {
		return ErrNotAllowed
	}
	s.info = info
	if s.zone = pim.LoadZone(info.Zone); s.zone == nil {
		s.zone = time.UTC
	}
	s.used, s.own = map[string]bool{}, nil
	if s.Own != nil {
		s.own = s.Own()
	}
	if s.bad == nil {
		s.bad = map[string]store.Hash{}
	}
	err = errors.Join(s.contacts(), s.calendars())
	if err == nil {
		s.cleanCopies()
	}
	return err
}

// uri addresses a table of our account, in the name of a sync program: Android
// then sets no marks, and shows deleted rows.
func (s *Sync) uri(table string) string {
	return "content://" + table + "?caller_is_syncadapter=true&account_name=" + url.QueryEscape(s.info.Account) + "&account_type=" + url.QueryEscape(s.info.Type)
}

func (s *Sync) mine() []string { return []string{s.info.Account, s.info.Type} }

func remembered(h store.Hash) string { return version + hex.EncodeToString(h[:]) }

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// skip remembers a file that cannot be shown, and says so once.
func (s *Sync) skip(r store.Record, err error) {
	if s.bad[r.Path] != r.Hash {
		s.bad[r.Path] = r.Hash
		if !errors.Is(err, errOther) {
			s.Log.Warn("not shown in the phone's apps", "file", r.Path, "err", err)
		}
	}
}

func (s *Sync) keepCopy(h store.Hash, b []byte) error {
	name := hex.EncodeToString(h[:])
	s.used[name] = true
	if _, err := s.Copies.Lstat(name); err == nil {
		return nil
	}
	f, err := s.Copies.Create("new")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return s.Copies.Rename("new", name)
}

func (s *Sync) copyOf(mark string) []byte {
	name, ok := strings.CutPrefix(mark, version)
	want, err := hex.DecodeString(name)
	if !ok || err != nil || len(want) != sha256.Size {
		return nil
	}
	f, err := s.Copies.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if got := sha256.Sum256(b); err != nil || !bytes.Equal(got[:], want) {
		return nil
	}
	return b
}

func (s *Sync) cleanCopies() {
	l, _ := s.Copies.ReadDir(".")
	for _, e := range l {
		if !s.used[e.Name()] {
			s.Copies.Remove(e.Name())
		}
	}
}

var errChanged = errors.New("changed meanwhile")

// save writes what was edited on the phone. edit gets the file as the phone had
// it, or nil for a new one, and returns the new content. What other devices
// changed since then is merged.
func (s *Sync) save(p, mark string, edit func(base []byte) ([]byte, error)) error {
	for try := 0; ; try++ {
		cur, rec, err := s.Store.Read(p)
		if errors.Is(err, fs.ErrNotExist) {
			cur, err = nil, nil
		}
		if err != nil {
			return err
		}
		base := s.copyOf(mark)
		// Without a copy of what the phone had, its old values count as edits too.
		unsure := base == nil && cur != nil && mark != "" && remembered(rec.Hash) != mark
		if cur != nil && remembered(rec.Hash) == mark || base == nil {
			base = cur
		}
		out, err := edit(base)
		if err != nil {
			return err
		}
		if err := pim.Check(p, out); err != nil {
			return err
		}
		if unsure && !bytes.Equal(out, cur) {
			if err := s.Store.Aside(rec); err != nil {
				return err
			}
		}
		if cur != nil && !bytes.Equal(base, cur) {
			// If they cannot be merged, the phone's is taken, as it is newer, and the
			// other is kept aside.
			b, exact, err := (pim.Merger{}).Merge(p, base, out, cur)
			if err == nil {
				out = b
			}
			if err != nil || !exact {
				if err := s.Store.Aside(rec); err != nil {
					return err
				}
			}
		}
		_, err = s.Store.Write(p, out, func(r *store.Record) error {
			if (r == nil) != (cur == nil) || r != nil && r.Hash != rec.Hash {
				return errChanged
			}
			return nil
		})
		if !errors.Is(err, errChanged) || try == 5 {
			return err
		}
	}
}

// remove deletes a file, unless it is not what the phone had. A change goes
// before a deletion.
func (s *Sync) remove(p, mark string) error {
	err := s.Store.Remove(p, func(r *store.Record) error {
		if r != nil && remembered(r.Hash) != mark {
			return errChanged
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errChanged) {
		return nil
	}
	return err
}

// A group of changes that belong together. Back counts from its start.
type group struct {
	ops []Op
	// done gets the ids.
	done func(ids []string) error
}

// apply does many groups at once, as each call is slow. If that fails, it does
// them one by one, so that only those with a problem are left out.
func (s *Sync) apply(authority string, groups []group) error {
	var errs []error
	for len(groups) > 0 {
		n, size, ops := 0, 0, []Op(nil)
		for n < len(groups) {
			g := groups[n]
			for _, o := range g.ops {
				size += 100 + len(o.Photo)
				for _, v := range o.Values {
					size += 2 * len(v)
				}
			}
			if n > 0 && (size > 300<<10 || len(ops)+len(g.ops) > 400) {
				break
			}
			start := len(ops)
			for _, o := range g.ops {
				if len(o.Back) > 0 {
					back := map[string]int{}
					for k, v := range o.Back {
						back[k] = v + start
					}
					o.Back = back
				}
				ops = append(ops, o)
			}
			n++
		}
		now := groups[:n]
		groups = groups[n:]
		ids, err := s.System.Apply(authority, ops)
		if err != nil && n > 1 {
			for _, g := range now {
				ids, err := s.System.Apply(authority, g.ops)
				errs = append(errs, err)
				if err == nil {
					errs = append(errs, g.finish(ids))
				}
			}
			continue
		}
		if errs = append(errs, err); err != nil {
			continue
		}
		for _, g := range now {
			errs = append(errs, g.finish(ids[:len(g.ops)]))
			ids = ids[len(g.ops):]
		}
	}
	return errors.Join(errs...)
}

func (g group) finish(ids []string) error {
	if g.done == nil {
		return nil
	}
	return g.done(ids)
}

// files lists what is in collections, such as contacts/personal/x.vcf.
func (s *Sync) files(dir, ext string) map[string]store.Record {
	out := map[string]store.Record{}
	for _, r := range s.Store.List(dir) {
		parts := strings.Split(r.Path, "/")
		if len(parts) == 3 && parts[1][0] != '.' && parts[2][0] != '.' && strings.EqualFold(path.Ext(parts[2]), ext) {
			out[r.Path] = r
		}
	}
	return out
}
