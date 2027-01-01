package mail

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"personalsync/store"
)

const (
	// batch is how many messages are added in one update, so that programs do
	// not have to wait long.
	batch = 200
	// strayAfter is how long a message without any state is kept. Its state
	// may still be on the way.
	strayAfter = time.Hour
	// settle groups files that arrive together.
	settle = 20 * time.Millisecond
)

// Syncer keeps a mail server and the files the same. Only one may use a Server.
type Syncer struct {
	Files  *store.Store
	Server Server
	Device string // short, unique among the user's devices, usable in file names
	Log    *slog.Logger

	// What follows is worked out again after a start or a failed update.
	ready  bool
	cursor store.Cursor
	todo   map[string]*wanted         // files to compare with the server
	refs   map[string]map[string]bool // message hash to state files
	of     map[string]string          // state file to message hash
	stray  map[string]time.Time       // messages without a state, and since when
	unused map[string]bool            // messages whose last copy a program removed
}

// wanted is a state file that has been read.
type wanted struct {
	text  string
	state State
}

// Run keeps both the same until ctx ends. Call Sync first to know that the
// server is up to date.
func (s *Syncer) Run(ctx context.Context) {
	tick := time.NewTicker(strayAfter / 4)
	defer tick.Stop()
	for {
		changed := s.Files.Changed()
		again := (<-chan time.Time)(nil)
		if err := s.Sync(); err != nil {
			s.Log.Error("mail not in step, will try again", "err", err)
			again = time.After(10 * time.Second)
			changed = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-s.Server.Changed():
		case <-changed:
			select {
			case <-ctx.Done():
				return
			case <-time.After(settle):
			}
		case <-again:
		case <-tick.C:
		}
	}
}

// Sync copies all changes, both ways.
func (s *Syncer) Sync() error {
	for {
		var done []string
		more := false
		err := s.Server.Update(func(tx Tx) (err error) {
			if !s.ready {
				if err := s.start(tx); err != nil {
					return err
				}
			}
			s.collect()
			// What programs changed goes first. Otherwise it would look as if
			// the files were ahead.
			if err := s.out(tx); err != nil {
				return err
			}
			done, more, err = s.in(tx)
			return err
		})
		if err != nil {
			s.ready = false
			return err
		}
		for _, p := range done {
			delete(s.todo, p)
		}
		s.tidy()
		if !more {
			return nil
		}
	}
}

func (s *Syncer) start(tx Tx) error {
	s.cursor = store.Cursor{}
	s.todo, s.refs, s.of = map[string]*wanted{}, map[string]map[string]bool{}, map[string]string{}
	s.stray, s.unused = map[string]time.Time{}, map[string]bool{}
	s.collect()
	linked, err := tx.Linked()
	if err != nil {
		return err
	}
	for _, key := range linked { // the file may be gone without a trace
		s.todo[key] = nil
	}
	for _, r := range s.Files.List(states) {
		if b, _, err := s.Files.Read(r.Path); err == nil {
			if st, err := parseState(string(b)); err == nil {
				s.refer(r.Path, st.Message)
				s.todo[r.Path] = &wanted{string(b), st}
				s.todo[messagePath(st.Message)] = nil
			}
		}
	}
	list, err := tx.Folders()
	if err != nil {
		return err
	}
	// The folders a new store starts with may have been removed elsewhere.
	known := slices.ContainsFunc(list, func(f LocalFolder) bool { return f.Key != "" })
	fresh := !known && len(s.Files.List(folders)) > 0
	for _, f := range list {
		if f.Key != "" {
			s.todo[f.Key] = nil
		} else if key := folderPath(f.Folder.Name); fresh && !s.exists(key) {
			if err := tx.LinkFolder(f.ID, key, ""); err != nil {
				return err
			}
		}
	}
	s.ready = true
	return nil
}

// collect notes which files have changed.
func (s *Syncer) collect() {
	epoch, list := s.Files.Since(s.cursor)
	for _, c := range list {
		if below(c.Record.Path, Root) {
			s.todo[c.Record.Path] = nil
		}
		s.cursor.Seq = c.Seq
	}
	s.cursor.Epoch = epoch
}

func (s *Syncer) exists(p string) bool {
	_, ok := s.Files.Stat(p)
	return ok
}

func (s *Syncer) refer(key, message string) {
	if s.of[key] == message {
		return
	}
	s.forget(key)
	s.of[key] = message
	if s.refs[message] == nil {
		s.refs[message] = map[string]bool{}
	}
	s.refs[message][key] = true
	delete(s.stray, message)
	delete(s.unused, message)
}

// forget returns the message that key was for, if that was its last one.
func (s *Syncer) forget(key string) (last string) {
	message, ok := s.of[key]
	if !ok {
		return ""
	}
	delete(s.of, key)
	delete(s.refs[message], key)
	if len(s.refs[message]) > 0 {
		return ""
	}
	delete(s.refs, message)
	s.stray[message] = time.Now()
	return message
}

// tidy deletes messages that nothing refers to.
func (s *Syncer) tidy() {
	for message, since := range s.stray {
		if !s.unused[message] && time.Since(since) < strayAfter {
			continue
		}
		if err := s.Files.Remove(messagePath(message), nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
			s.Log.Warn("cannot delete message file", "err", err)
			continue
		}
		delete(s.stray, message)
		delete(s.unused, message)
	}
}

func (s *Syncer) write(p, text string) error {
	_, err := s.Files.Write(p, []byte(text), nil)
	return err
}

func (s *Syncer) remove(p string) error {
	if err := s.Files.Remove(p, nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// out copies what programs changed to the files.
func (s *Syncer) out(tx Tx) error {
	list, err := tx.Changes()
	if err != nil {
		return err
	}
	for _, m := range list {
		switch {
		case m.Gone && m.Key == "":
		case m.Gone:
			err = errors.Join(s.remove(m.Key), tx.Unlink(m.Key))
			if last := s.forget(m.Key); last != "" {
				s.unused[last] = true
			}
		case m.Key == "":
			err = s.outNew(tx, m)
		default:
			err = s.outChanged(tx, m)
		}
		if err != nil {
			return err
		}
	}
	return s.outFolders(tx)
}

func (s *Syncer) outNew(tx Tx, m Message) error {
	b, err := tx.Content(m.ID)
	if errors.Is(err, fs.ErrNotExist) {
		s.Log.Warn("the content of a message is lost", "folder", m.State.Folder)
		return nil
	}
	if err != nil {
		return err
	}
	m.State.Message = hash(b)
	text := m.State.encode()
	// A file with this name and no link was written just before a crash, unless
	// it is linked: then the server has been filled again and reuses its IDs.
	key := ""
	for i := m.ID; ; i += 1 << 32 {
		key = fmt.Sprintf("%s/%s-%s-%d.json", states, m.State.Message[:16], s.Device, i)
		if other, err := tx.Message(key); err != nil {
			return err
		} else if other == nil {
			break
		}
	}
	// The message first: a state is of no use without it.
	if err := errors.Join(s.write(messagePath(m.State.Message), string(b)), s.write(key, text)); err != nil {
		return err
	}
	s.refer(key, m.State.Message)
	return tx.Link(m.ID, key, text)
}

func (s *Syncer) outChanged(tx Tx, m Message) error {
	old, err := parseState(m.Synced)
	if err != nil {
		return err
	}
	mine := m.State
	mine.Message, mine.Received = old.Message, old.Received
	text := mine.encode()
	if text == old.encode() {
		return nil
	}
	want := mine
	if b, _, err := s.Files.Read(m.Key); err == nil {
		if theirs, err := parseState(string(b)); err == nil {
			want = mergeState(old, mine, theirs)
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		// Removed elsewhere, but still in use here. Keep it.
		b, err := tx.Content(m.ID)
		if errors.Is(err, fs.ErrNotExist) {
			s.todo[m.Key] = nil // too late, so in removes it here as well
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.write(messagePath(old.Message), string(b)); err != nil {
			return err
		}
	} else {
		return err
	}
	if err := s.write(m.Key, want.encode()); err != nil {
		return err
	}
	s.refer(m.Key, old.Message)
	s.todo[m.Key] = nil // in applies what others changed
	return tx.Link(m.ID, m.Key, text)
}

func (s *Syncer) outFolders(tx Tx) error {
	list, err := tx.Folders()
	if err != nil {
		return err
	}
	for _, f := range list {
		key, text := folderPath(f.Folder.Name), f.Folder.encode()
		if f.Gone {
			err = errors.Join(s.remove(f.Key), tx.UnlinkFolder(f.ID))
		} else if f.Key != key { // new or renamed
			if f.Key != "" {
				if err := s.remove(f.Key); err != nil {
					return err
				}
			}
			if !s.exists(key) {
				want := f.Folder
				if old, err := parseFolder(f.Synced); err == nil && f.Key != "" {
					// Subscriptions are by name. Not all programs renew them.
					want.Hidden = old.Hidden
				}
				if err := s.write(key, want.encode()); err != nil {
					return err
				}
			}
			s.todo[key] = nil
			err = tx.LinkFolder(f.ID, key, text)
		} else if f.Synced != "" && f.Synced != text {
			want := f.Folder
			old, err1 := parseFolder(f.Synced)
			if b, _, err := s.Files.Read(key); err == nil && err1 == nil {
				if theirs, err := parseFolder(string(b)); err == nil {
					want = mergeFolder(old, want, theirs)
				}
			}
			s.todo[key] = nil
			err = errors.Join(s.write(key, want.encode()), tx.LinkFolder(f.ID, key, text))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// in copies changed files to the server. It returns the files that need no
// more attention, and whether there is more to do straight away.
func (s *Syncer) in(tx Tx) (done []string, more bool, err error) {
	if len(s.todo) == 0 {
		return nil, false, nil
	}
	list, err := tx.Folders()
	if err != nil {
		return nil, false, err
	}
	byKey := map[string]*LocalFolder{}
	for _, f := range list {
		if !f.Gone {
			byKey[f.Key] = &f
		}
	}

	var add []string
	todo := slices.Collect(maps.Keys(s.todo))
	// Messages last: whether one is missed depends on the states.
	slices.SortFunc(todo, func(a, b string) int {
		return cmp.Or(cmp.Compare(b2i(below(a, messages)), b2i(below(b, messages))), cmp.Compare(a, b))
	})
	for _, p := range todo {
		switch {
		case below(p, folders):
			err = s.inFolder(tx, p, byKey)
		case below(p, messages):
			err = s.inMessage(tx, p, &add)
		case below(p, states):
			var isNew bool
			if isNew, err = s.inState(tx, p, byKey); isNew {
				add = append(add, p)
				continue // not done yet
			}
		}
		if err != nil {
			return nil, false, err
		}
		done = append(done, p)
	}

	// New ones in the order they were received, which many programs show.
	slices.SortFunc(add, func(a, b string) int {
		x, y := s.todo[a], s.todo[b]
		if x == nil || y == nil {
			return cmp.Or(cmp.Compare(b2i(x == nil), b2i(y == nil)), cmp.Compare(a, b))
		}
		return cmp.Or(x.state.Received.Compare(y.state.Received), cmp.Compare(a, b))
	})
	add = slices.Compact(add)
	for i, p := range add {
		if i == batch {
			return done, true, nil
		}
		if w := s.todo[p]; w != nil {
			if err := s.inNew(tx, p, w, byKey); err != nil {
				return nil, false, err
			}
			done = append(done, p)
		} else {
			more = true // queued by inMessage, not read yet
		}
	}
	if more {
		return done, true, nil
	}
	return done, false, s.sweep(tx)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// inMessage deals with a message file that came or went.
func (s *Syncer) inMessage(tx Tx, p string, add *[]string) error {
	name := strings.TrimSuffix(p[strings.LastIndex(p, "/")+1:], ".eml")
	if len(name) != 64 || messagePath(name) != p {
		return nil
	}
	have := s.exists(p)
	if len(s.refs[name]) == 0 {
		if _, ok := s.stray[name]; have && !ok {
			s.stray[name] = time.Now()
		} else if !have {
			delete(s.stray, name)
		}
		return nil
	}
	for key := range s.refs[name] {
		m, err := tx.Message(key)
		if err != nil {
			return err
		}
		switch {
		case m == nil && have:
			if _, ok := s.todo[key]; !ok {
				s.todo[key] = nil
				*add = append(*add, key)
			}
		case m != nil && !have:
			// Deleted by a device that did not know it is still in use.
			b, err := tx.Content(m.ID)
			if errors.Is(err, fs.ErrNotExist) {
				// Such as deleted by hand. Another device may still have it.
				s.Log.Warn("the content of a message is lost", "path", p)
				continue
			}
			if err != nil {
				return err
			}
			if hash(b) != name {
				s.Log.Warn("the mail server's copy differs, cannot restore message file", "path", p)
				continue
			}
			if err := s.write(p, string(b)); err != nil {
				return err
			}
			have = true
		}
	}
	return nil
}

// inState compares a message's state with the server. It reports true if the
// message is new.
func (s *Syncer) inState(tx Tx, p string, byKey map[string]*LocalFolder) (bool, error) {
	m, err := tx.Message(p)
	if err != nil {
		return false, err
	}
	w := s.todo[p]
	if w == nil {
		b, _, err := s.Files.Read(p)
		if errors.Is(err, fs.ErrNotExist) {
			s.forget(p)
			if m == nil {
				return false, nil
			}
			return false, errors.Join(tx.Remove(m.ID), tx.Unlink(p))
		}
		if err != nil {
			return false, err
		}
		w = &wanted{text: string(b)}
		if w.state, err = parseState(w.text); err != nil {
			s.Log.Warn("cannot use message state", "path", p, "err", err)
			return false, nil
		}
		s.refer(p, w.state.Message)
		s.todo[p] = w
	}
	if m == nil {
		return true, nil
	}
	if m.Synced == w.text {
		return false, nil
	}
	if m.State.Folder != w.state.Folder {
		// To mail programs a move is a removal and a new message.
		b, err := tx.Content(m.ID)
		if errors.Is(err, fs.ErrNotExist) {
			// Lost, such as deleted by hand. It is new if it arrives again.
			s.Log.Warn("the content of a message is lost", "path", p)
			return true, errors.Join(tx.Remove(m.ID), tx.Unlink(p))
		}
		if err != nil {
			return false, err
		}
		if ok, err := s.folder(tx, w.state.Folder, byKey); !ok {
			return false, err
		}
		if err := errors.Join(tx.Remove(m.ID), tx.Unlink(p)); err != nil {
			return false, err
		}
		return false, s.add(tx, p, w, b)
	}
	if err := tx.SetFlags(m.ID, w.state.Flags); err != nil {
		return false, err
	}
	return false, tx.Link(m.ID, p, w.text)
}

func (s *Syncer) inNew(tx Tx, p string, w *wanted, byKey map[string]*LocalFolder) error {
	mp := messagePath(w.state.Message)
	b, _, err := s.Files.Read(mp)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // inMessage continues when it arrives
	}
	if err != nil {
		return err
	}
	if hash(b) != w.state.Message {
		s.Log.Warn("damaged message file", "path", mp)
		return nil
	}
	if ok, err := s.folder(tx, w.state.Folder, byKey); !ok {
		return err
	}
	return s.add(tx, p, w, b)
}

func (s *Syncer) add(tx Tx, p string, w *wanted, content []byte) error {
	id, err := tx.Add(w.state, content)
	if err != nil {
		return err
	}
	return tx.Link(id, p, w.text)
}

// folder makes sure that a folder exists. One that is only there because a
// message is in it has a link without text. It goes when it is empty, unless
// its own file arrives. This way it does not matter which file comes first.
func (s *Syncer) folder(tx Tx, name string, byKey map[string]*LocalFolder) (bool, error) {
	key := folderPath(name)
	if byKey[key] != nil {
		return true, nil
	}
	id, err := tx.AddFolder(Folder{Name: name})
	if errors.Is(err, ErrName) {
		s.Log.Warn("cannot show messages", "folder", name, "err", err)
		return false, nil
	}
	if err != nil {
		return false, err
	}
	byKey[key] = &LocalFolder{ID: id, Link: Link{Key: key}, Folder: Folder{Name: name}}
	return true, tx.LinkFolder(id, key, "")
}

func (s *Syncer) inFolder(tx Tx, p string, byKey map[string]*LocalFolder) error {
	have := byKey[p]
	b, _, err := s.Files.Read(p)
	if errors.Is(err, fs.ErrNotExist) {
		if have != nil && have.Synced != "" {
			have.Synced = ""
			return tx.LinkFolder(have.ID, p, "") // sweep removes it once it is empty
		}
		return nil
	}
	if err != nil {
		return err
	}
	text := string(b)
	f, err := parseFolder(text)
	if err != nil || folderPath(f.Name) != p {
		s.Log.Warn("cannot use mail folder", "path", p, "err", err)
		return nil
	}
	if have == nil {
		id, err := tx.AddFolder(f)
		if errors.Is(err, ErrName) {
			s.Log.Warn("cannot show mail folder", "folder", f.Name, "err", err)
			return nil
		}
		if err != nil {
			return err
		}
		have = &LocalFolder{ID: id, Link: Link{Key: p}, Folder: f}
		byKey[p] = have
	} else if have.Synced == text {
		return nil
	} else if err := tx.SetFolder(have.ID, f); err != nil {
		return err
	}
	have.Synced = text
	return tx.LinkFolder(have.ID, p, text)
}

// sweep removes empty folders that have no file.
func (s *Syncer) sweep(tx Tx) error {
	list, err := tx.Folders()
	if err != nil {
		return err
	}
	list = slices.DeleteFunc(list, func(f LocalFolder) bool { return f.Gone })
	slices.SortFunc(list, func(a, b LocalFolder) int { return cmp.Compare(b.Folder.Name, a.Folder.Name) })
	kept := map[string]bool{} // folders with something below them
	for _, f := range list {
		if f.Key != "" && f.Synced == "" && f.Messages == 0 && !kept[f.Folder.Name] && f.Folder.Name != "Inbox" {
			if err := errors.Join(tx.RemoveFolder(f.ID), tx.UnlinkFolder(f.ID)); err != nil {
				return err
			}
			continue
		}
		for n := f.Folder.Name; strings.Contains(n, "/"); {
			n = n[:strings.LastIndex(n, "/")]
			kept[n] = true
		}
	}
	return nil
}
