package news

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/mail"
	"personalsync/person"
	"personalsync/post"
)

const (
	indexFile = "index"
	postsDir  = "posts"
	tmpDir    = "new"
	tooEarly  = 24 * time.Hour
	// mostDaily is how many posts of one person are taken for one day, in each
	// group. It stops a program that goes wild, or is made to.
	mostDaily = 1000
	mostHops  = 64
	// mostCancel is the size of the largest deletion, in bytes. Ours have about 2000.
	mostCancel = 32 << 10
	mismatch   = ".MISMATCH"
	posted     = ".POSTED"
)

// Reasons for not taking a post.
var (
	ErrNotCarried = errors.New("this device does not carry that group")
	ErrNotAllowed = errors.New("the author may not do that in this group")
	ErrOld        = errors.New("the post is too old")
	ErrDeleted    = errors.New("the post was deleted")
	ErrFull       = errors.New("too many posts by the same person")
)

// Keep is how a device carries a group.
type Keep struct {
	Days int `json:"days,omitempty"` // 0 is as the owner says
}

// Entry is what the index has about a post. Seq counts up as posts arrive here.
type Entry struct {
	Seq     uint64      `json:"seq"`
	Group   string      `json:"group"`
	Key     string      `json:"key"`
	ID      string      `json:"id"`
	Refs    []string    `json:"refs,omitempty"`
	Author  person.ID   `json:"author"`
	Device  identity.ID `json:"device"`
	Name    string      `json:"name"`
	Subject string      `json:"subject"`
	Date    time.Time   `json:"date"`
	Size    int64       `json:"size"`
	Control string      `json:"control,omitempty"`
	Follows bool        `json:"follows,omitempty"` // see post.Post
	Path    []string    `json:"path"`
	Num     int64       `json:"num,omitempty"` // in its group, for newsreaders

	certified time.Time // see certifiedAt
}

func (e *Entry) newer(than *Entry) bool {
	return than == nil || cmp.Or(e.Date.Compare(than.Date), cmp.Compare(e.ID, than.ID)) > 0
}

// Peer is a device that a post comes from or goes to.
type Peer struct {
	Device identity.ID
	Person person.ID // of the user, for an own device
	Own    bool
}

type cursor struct {
	Epoch  string            `json:"epoch"`
	Groups map[string]uint64 `json:"groups"`
}

// line is one of the index file.
type line struct {
	Epoch   string            `json:"epoch,omitempty"`
	Seq     uint64            `json:"seq,omitempty"`
	Add     *Entry            `json:"add,omitempty"`
	Drop    string            `json:"drop,omitempty"`
	Peer    *identity.ID      `json:"peer,omitempty"`
	Cursor  *cursor           `json:"cursor,omitempty"`
	Horizon *horizon          `json:"horizon,omitempty"`
	High    *high             `json:"high,omitempty"`
	Gone    *person.Statement `json:"-"`
	GoneIs  string            `json:"gone,omitempty"`
}

// horizon is until when posts were deleted for lack of space, so that they are
// not fetched again.
type horizon struct {
	Group string    `json:"group"`
	Until time.Time `json:"until"`
}

// high is the last number given to a post in a group. Newsreaders remember what
// they have by number, so none is used twice.
type high struct {
	Group string `json:"group"`
	Num   int64  `json:"num"`
}

type group struct {
	Group
	control   *Entry // the newgroup or rmgroup that counts
	entries   []*Entry
	byID      map[string][]*Entry
	cancelled map[string]map[person.ID]bool // by Message-ID, who said so
	daily     map[string]int
	horizon   time.Time
}

func newGroup(name string) *group {
	owner, _ := OwnerOf(name)
	return &group{Group: Group{Name: name, Owner: owner}, byID: map[string][]*Entry{}, cancelled: map[string]map[person.ID]bool{}, daily: map[string]int{}}
}

func day(who person.ID, at time.Time) string { return who.String()[:20] + at.UTC().Format("20060102") }

// Options for Open.
type Options struct {
	Lines disk.Lines // seals the index
	// Index is where the index goes, if not with the posts. Lines are added to it,
	// which an encrypted folder would not put on the disk at once.
	Index disk.FS
	Log   *slog.Logger
	// Gone returns what is known about removed devices of a person. May be nil.
	Gone func(person.ID) []person.Statement
	// Limit returns how many bytes all posts may take. May be nil.
	Limit func() int64
	Now   func() time.Time
}

// Store has the posts of the groups that this device carries.
type Store struct {
	disk disk.FS
	o    Options

	mu      sync.Mutex
	epoch   string
	seq     uint64
	groups  map[string]*group
	keep    map[string]Keep
	entries map[string]*Entry // by key
	cursors map[identity.ID]cursor
	gone    map[identity.ID]person.Statement // of people who need not be friends
	total   int64
	f       disk.File
	lines   int
	closed  bool
	changed chan struct{}
	again   chan struct{} // closed when what is wanted from others has changed
}

// Open reads the index in d. Nothing is carried until SetCarried.
func Open(d disk.FS, o Options) (*Store, error) {
	if o.Index == nil {
		o.Index = d
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	s := &Store{
		disk: d, o: o, groups: map[string]*group{}, keep: map[string]Keep{}, entries: map[string]*Entry{},
		cursors: map[identity.ID]cursor{}, gone: map[identity.ID]person.Statement{}, changed: make(chan struct{}), again: make(chan struct{}),
	}
	d.RemoveAll(tmpDir) // left from when the computer was stopped
	for _, x := range []string{postsDir, tmpDir} {
		if err := d.MkdirAll(x); err != nil {
			return nil, err
		}
	}
	if err := s.load(); err != nil {
		o.Log.Warn("the index of posts is damaged and made again from the posts", "err", err)
		s.epoch, s.seq, s.total = "", 0, 0
		s.groups, s.entries, s.cursors = map[string]*group{}, map[string]*Entry{}, map[identity.ID]cursor{}
		s.rebuild()
	}
	s.tidy()
	return s, s.compact()
}

func (s *Store) load() error {
	b, err := disk.ReadFile(s.o.Index, indexFile)
	if errors.Is(err, fs.ErrNotExist) {
		s.rebuild() // there may be posts all the same, as after converting the storage
		return nil
	}
	if err != nil {
		return err
	}
	all := map[string]*Entry{}
	for len(b) > 0 {
		one, rest, whole := bytes.Cut(b, []byte("\n"))
		if !whole {
			break // the computer stopped while it was written
		}
		b = rest
		one, err := s.o.Lines.Open(one)
		var l line
		if err == nil {
			err = json.Unmarshal(one, &l)
		}
		if err != nil {
			return err
		}
		switch {
		case l.Epoch != "":
			s.epoch = l.Epoch
			s.seq = max(s.seq, l.Seq)
		case l.Add != nil:
			all[l.Add.Key] = l.Add
			if l.Add.Num > 0 {
				g := s.group(l.Add.Group)
				g.High = max(g.High, l.Add.Num)
			}
			s.seq = max(s.seq, l.Add.Seq)
		case l.Drop != "":
			delete(all, l.Drop)
		case l.Peer != nil && l.Cursor != nil:
			s.cursors[*l.Peer] = *l.Cursor
		case l.High != nil:
			g := s.group(l.High.Group)
			g.High = max(g.High, l.High.Num)
		case l.Horizon != nil:
			s.group(l.Horizon.Group).horizon = l.Horizon.Until
		case l.GoneIs != "":
			if st, err := person.ParseStatement(l.GoneIs); err == nil {
				s.gone[st.Device] = st
			}
		}
	}
	s.fill(all)
	return nil
}

// fill puts entries in memory, in the order in which they arrived.
func (s *Store) fill(all map[string]*Entry) {
	list := slices.SortedFunc(maps.Values(all), func(x, y *Entry) int { return cmp.Compare(x.Seq, y.Seq) })
	for _, e := range list {
		if _, err := s.disk.Lstat(file(e.Key)); err != nil {
			continue // it is fetched again some day
		}
		s.put(e)
		if e == s.groups[e.Group].control {
			if p, err := s.parse(e.Key); err == nil {
				s.govern(s.groups[e.Group], e, p)
			}
		}
	}
}

// files calls f for each post on the disk.
func (s *Store) files(f func(key string)) {
	dirs, _ := s.disk.ReadDir(postsDir)
	for _, d := range dirs {
		list, _ := s.disk.ReadDir(path.Join(postsDir, d.Name()))
		for _, x := range list {
			if key, ok := strings.CutSuffix(x.Name(), ".eml"); ok && len(key) > 2 && key[:2] == d.Name() {
				f(key)
			}
		}
	}
}

func (s *Store) rebuild() {
	var list []*Entry
	s.files(func(key string) {
		b, err := disk.ReadFile(s.disk, file(key))
		if err != nil {
			return
		}
		hops, rest, err := splitPath(b)
		if err != nil {
			return
		}
		if p, err := post.Parse(rest); err == nil && KeyOf(p) == key {
			list = append(list, entryOf(p, hops, len(b)))
		}
	})
	slices.SortFunc(list, func(x, y *Entry) int { return cmp.Or(x.Date.Compare(y.Date), cmp.Compare(x.ID, y.ID)) })
	all := map[string]*Entry{}
	for _, e := range list {
		s.seq++
		e.Seq = s.seq
		all[e.Key] = e
	}
	s.fill(all)
}

// tidy deletes posts that are not in the index, such as those that the computer
// was stopped in the middle of.
func (s *Store) tidy() {
	s.files(func(key string) {
		if s.entries[key] == nil {
			s.disk.Remove(file(key))
		}
	})
}

func entryOf(p post.Post, hops []string, size int) *Entry {
	return &Entry{
		Group: p.Group, Key: KeyOf(p), ID: p.ID, Refs: p.References, Author: p.Author, Device: p.Device,
		Name: p.Name, Subject: p.Subject, Date: p.Date, Size: int64(size), Control: p.Control, Follows: p.Follows(), Path: hops,
	}
}

func file(key string) string { return path.Join(postsDir, key[:2], key+".eml") }

func (s *Store) group(name string) *group {
	g := s.groups[name]
	if g == nil {
		g = newGroup(name)
		s.groups[name] = g
	}
	return g
}

// Close stops all writing.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.f.Close()
}

func (s *Store) encode(l line) ([]byte, error) {
	b, err := json.Marshal(l)
	if err == nil {
		b, err = s.o.Lines.Seal(b)
	}
	return append(b, '\n'), err
}

func (s *Store) write(l line) error {
	if s.closed {
		return errors.New("closed")
	}
	b, err := s.encode(l)
	if err != nil {
		return err
	}
	if _, err := s.f.Write(b); err != nil {
		return errors.Join(err, s.compact()) // a partial line would spoil the next one
	}
	if s.lines++; s.lines > 10000+4*len(s.entries) {
		return s.compact()
	}
	return nil
}

func (s *Store) compact() error {
	if s.epoch == "" {
		s.epoch = rand.Text()
	}
	var buf bytes.Buffer
	var bad error
	n := 0
	add := func(l line) {
		b, err := s.encode(l)
		bad = errors.Join(bad, err)
		buf.Write(b)
		n++
	}
	add(line{Epoch: s.epoch, Seq: s.seq})
	for _, e := range s.entries {
		add(line{Add: e})
	}
	for id, c := range s.cursors {
		add(line{Peer: &id, Cursor: &c})
	}
	for name, g := range s.groups {
		if g.High > 0 {
			add(line{High: &high{name, g.High}})
		}
		if !g.horizon.IsZero() {
			add(line{Horizon: &horizon{name, g.horizon}})
		}
	}
	for _, st := range s.gone {
		add(line{GoneIs: st.String()})
	}
	if bad != nil {
		return bad
	}
	const tmp = indexFile + ".new"
	f, err := s.o.Index.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(buf.Bytes())
	if err = errors.Join(err, f.Sync()); err == nil {
		err = s.o.Index.Rename(tmp, indexFile)
	}
	if err != nil {
		f.Close()
		return err
	}
	s.o.Index.SyncDir(".")
	if s.f != nil {
		s.f.Close()
	}
	s.f, s.lines = f, n
	return nil
}

func (s *Store) tell() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// Changed returns a channel that is closed at the next change.
func (s *Store) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

// Kick makes everyone look again, after something outside of the store changed.
func (s *Store) Kick() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.dropGone()
	}
	s.tell()
}

func (s *Store) startAgain() {
	close(s.again)
	s.again = make(chan struct{})
}

// SetCarried says which groups this device has. The posts of others are deleted.
func (s *Store) SetCarried(now map[string]Keep) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if maps.Equal(s.keep, now) {
		return nil
	}
	old := s.keep
	s.keep = map[string]Keep{}
	for name, k := range now {
		if _, ok := OwnerOf(name); ok {
			s.keep[name] = k
			s.group(name)
			if o, ok := old[name]; ok && o != k {
				s.forget(name) // more may be wanted
			}
		}
	}
	var err error
	for name, g := range s.groups {
		if _, ok := s.keep[name]; ok {
			continue
		}
		for _, e := range slices.Clone(g.entries) {
			err = errors.Join(err, s.drop(e))
		}
		s.forget(name)
		delete(s.groups, name)
	}
	s.startAgain()
	s.tell()
	return errors.Join(err, s.expire())
}

// forget makes others offer everything in a group again.
func (s *Store) forget(name string) {
	for id, c := range s.cursors {
		if _, ok := c.Groups[name]; ok {
			delete(c.Groups, name)
			s.write(line{Peer: &id, Cursor: &c})
		}
	}
}

// Groups returns those that are carried, by name.
func (s *Store) Groups() []Group {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Group
	for name := range s.keep {
		out = append(out, s.groups[name].Group)
	}
	slices.SortFunc(out, func(x, y Group) int { return cmp.Compare(x.Name, y.Name) })
	return out
}

// Group returns one that is carried.
func (s *Store) Group(name string) (Group, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.keep[name]; !ok {
		return Group{}, false
	}
	return s.groups[name].Group, true
}

// ByID returns the posts with a Message-ID in any group, the first one to arrive
// first.
func (s *Store) ByID(id string) (out []*Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name := range s.keep {
		out = append(out, s.groups[name].byID[id]...)
	}
	slices.SortFunc(out, func(x, y *Entry) int { return cmp.Compare(x.Seq, y.Seq) })
	return out
}

// Entries returns the posts of a group in the order in which they arrived,
// without control messages. They must not be changed.
func (s *Store) Entries(name string) []*Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groups[name]
	if g == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(g.entries), func(e *Entry) bool { return e.Control != "" })
}

// Find returns the posts with a Message-ID. There is usually one, but a
// dishonest person can use that of somebody else.
func (s *Store) Find(name, id string) []*Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.groups[name]; g != nil {
		return slices.Clone(g.byID[id])
	}
	return nil
}

// After returns the posts that arrived after since, in all groups, and the number
// of the last one.
func (s *Store) After(since uint64) (list []*Entry, last uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if e.Seq > since && e.Control == "" {
			list = append(list, e)
		}
	}
	slices.SortFunc(list, func(x, y *Entry) int { return cmp.Compare(x.Seq, y.Seq) })
	return list, s.seq
}

// Get returns the entry of a post.
func (s *Store) Get(key string) (*Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	return e, ok
}

// Control returns the message with the settings of a group, to show it to others.
func (s *Store) Control(name string) (key string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.groups[name]; g != nil && g.control != nil {
		return g.control.Key, true
	}
	return "", false
}

// Read returns a post as it is stored.
func (s *Store) Read(key string) ([]byte, error) {
	s.mu.Lock()
	_, ok := s.entries[key]
	s.mu.Unlock()
	if !ok {
		return nil, fs.ErrNotExist
	}
	return disk.ReadFile(s.disk, file(key))
}

// IsIndex says which files Open makes again if they are missing.
func IsIndex(name string) bool { return strings.HasPrefix(name, indexFile) }

// Post reads and checks a post, without its Path.
func (s *Store) Post(key string) (post.Post, error) { return s.parse(key) }

func (s *Store) parse(key string) (post.Post, error) {
	b, err := disk.ReadFile(s.disk, file(key))
	if err != nil {
		return post.Post{}, err
	}
	_, rest, err := splitPath(b)
	if err != nil {
		return post.Post{}, err
	}
	return post.Parse(rest)
}

// Size returns how many bytes all posts take.
func (s *Store) Size() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total
}

// KeyOf names a post. What it holds is left out, as somebody could make two with
// one ID, of which only one can count.
func KeyOf(p post.Post) string {
	h := sha256.Sum256([]byte(p.Group + "\n" + p.Author.String() + "\n" + p.ID))
	return hex.EncodeToString(h[:20])
}

// Short is how a device is named in Path.
func Short(d identity.ID) string { return strings.TrimSuffix(d.Onion(), ".onion") }

func splitPath(raw []byte) (hops []string, rest []byte, err error) {
	fields, body := mail.SplitHeader(raw)
	found := false
	fields = slices.DeleteFunc(fields, func(f string) bool {
		if !mail.FieldIs(f, "Path") {
			return false
		}
		if found {
			err = errors.New("the post has two paths")
		}
		found = true
		_, v, _ := strings.Cut(f, ":")
		hops = strings.Split(strings.Join(strings.Fields(v), ""), "!")
		return true
	})
	if err != nil {
		return nil, nil, err
	}
	for _, h := range hops {
		if h == "" || len(h) > 100 || strings.ContainsFunc(h, func(r rune) bool { return r <= ' ' || r > '~' }) {
			return nil, nil, errors.New("the post has an unusable path")
		}
	}
	return hops, mail.JoinHeader(fields, body), nil
}

// WithPath puts Path in front of a post.
func WithPath(hops []string, rest []byte) []byte {
	var b strings.Builder
	b.WriteString("Path: ")
	for i, h := range hops {
		if i > 0 {
			b.WriteString("!")
			if i%8 == 0 {
				b.WriteString("\r\n ") // lines have a limit
			}
		}
		b.WriteString(h)
	}
	b.WriteString("\r\n")
	return append([]byte(b.String()), rest...)
}

// Outgoing returns a post as this device hands it over.
func (s *Store) Outgoing(key string, self identity.ID) ([]byte, error) {
	b, err := s.Read(key)
	if err != nil {
		return nil, err
	}
	hops, rest, err := splitPath(b)
	if err != nil {
		return nil, err
	}
	return WithPath(append([]string{Short(self)}, hops...), rest), nil
}

// Add takes a post that the user has made on this device.
func (s *Store) Add(p post.Post) (string, error) {
	return s.take(WithPath([]string{posted}, p.Raw), nil)
}

// Accept takes a post from another device, if it is allowed and news.
func (s *Store) Accept(raw []byte, from Peer) (key string, err error) { return s.take(raw, &from) }

func (s *Store) take(raw []byte, from *Peer) (string, error) {
	hops, rest, err := splitPath(raw)
	if err != nil {
		return "", err
	}
	if from != nil && (len(hops) == 0 || hops[0] != Short(from.Device)) {
		// Who handed it over is certain. What that device says about the way before is not.
		hops = append([]string{Short(from.Device), mismatch}, hops...)
	}
	if len(hops) > mostHops {
		return "", errors.New("the post has come a suspiciously long way")
	}
	p, err := post.Parse(rest)
	if err != nil {
		return "", err
	}
	key := KeyOf(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", errors.New("closed")
	}
	if s.entries[key] != nil {
		return key, nil
	}
	g := s.groups[p.Group]
	if _, ok := s.keep[p.Group]; !ok || g == nil {
		return "", ErrNotCarried
	}
	now := s.o.Now()
	if p.Date.After(now.Add(tooEarly)) {
		return "", errors.New("the post is from the future")
	}
	if st, ok := s.removed(p.Author, p.Device); ok && !p.Statement.Newer(st) && (p.Control != "" || !p.Date.Before(st.Time)) {
		// A thief can still write with an old date, but that is all.
		return "", errors.New("the post is from a device that its owner has removed")
	}
	content := WithPath(hops, rest)
	e := entryOf(p, hops, len(content))
	if err := s.judge(g, e, p, from); err != nil {
		return "", err
	}
	if err := s.disk.MkdirAll(path.Dir(file(key))); err != nil {
		return "", err
	}
	if err := disk.Put(s.disk, tmpDir, file(key), content); err != nil {
		return "", err
	}
	s.seq++
	e.Seq, e.Num = s.seq, s.number(g)
	if err := s.write(line{Add: e}); err != nil {
		s.disk.Remove(file(key))
		return "", err
	}
	before := g.control
	s.put(e)
	if g.control != before {
		s.govern(g, e, p)
		if before != nil {
			s.drop(before)
			s.forget(g.Name) // what was refused before may now be right
		}
		s.startAgain()
		if g.Removed {
			for _, x := range slices.Clone(g.entries) {
				if x != e {
					s.drop(x)
				}
			}
		}
	}
	if id, ok := p.Cancels(); ok {
		for _, x := range slices.Clone(g.byID[id]) {
			if g.cancels(x) {
				s.drop(x)
			}
		}
	}
	s.shrink()
	s.tell()
	if s.entries[key] == nil {
		return "", ErrOld // there is no room for it
	}
	return key, nil
}

// judge says whether a post may be in a group.
func (s *Store) judge(g *group, e *Entry, p post.Post, from *Peer) error {
	what, _, _ := strings.Cut(p.Control, " ")
	what = strings.ToLower(what)
	may := func(g Group) bool { // hand it over
		return from == nil || from.Own || g.Member(from.Person)
	}
	if what == "newgroup" || what == "rmgroup" {
		f := strings.Fields(p.Control)
		if p.Author != g.Owner || len(f) < 2 || f[1] != g.Name {
			return ErrNotAllowed
		}
		if g.control != nil && !e.newer(g.control) {
			return ErrOld
		}
		// Both bring the settings: whoever comes later has to know to whom the
		// news that a group is gone may go.
		set, err := parseSettings(p.Text)
		if err != nil {
			return err
		}
		if g.Known && set.Kind != g.Settings.Kind {
			return errors.New("a group cannot be made public or private afterwards")
		}
		if !may(Group{Name: g.Name, Owner: g.Owner, Settings: set, Known: true}) {
			return ErrNotAllowed
		}
		return nil
	}
	if !g.Known || g.Removed {
		return errors.New("the settings of the group are not known, or it was removed")
	}
	if !may(g.Group) {
		return ErrNotAllowed
	}
	if limit, ok := s.oldest(g); ok && p.Date.Before(limit) || !p.Date.After(g.horizon) {
		return ErrOld
	}
	if g.daily[day(p.Author, p.Date)] >= mostDaily {
		return ErrFull
	}
	yes, onlyReplies := g.MayPost(p.Author)
	if id, ok := p.Cancels(); ok {
		if len(p.Raw) > mostCancel {
			return errors.New("that is too large for a deletion")
		}
		if g.mayDelete(p.Author) {
			return nil
		}
		// Older settings may not say who could post before.
		if slices.ContainsFunc(g.byID[id], func(x *Entry) bool { return x.Author == p.Author }) {
			return nil
		}
		return ErrNotAllowed
	}
	switch {
	case p.Control != "":
		return errors.New("unknown control message")
	case !yes:
		return ErrNotAllowed
	case len(p.Raw) > g.Settings.Most:
		return errors.New("the post is larger than the group allows")
	case g.cancels(e):
		return ErrDeleted
	case onlyReplies && len(p.References) == 0:
		return errors.New("only replies are allowed in this group")
	}
	return nil
}

// cancels says whether a post was deleted by its author, or the owner of the group.
func (g *group) cancels(e *Entry) bool {
	c := g.cancelled[e.ID]
	return e.Control == "" && (c[e.Author] || c[g.Owner])
}

func (s *Store) removed(who person.ID, d identity.ID) (person.Statement, bool) {
	if st, ok := s.gone[d]; ok && st.Person == who {
		return st, true
	}
	if s.o.Gone != nil {
		for _, st := range s.o.Gone(who) {
			if st.Device == d {
				return st, true
			}
		}
	}
	return person.Statement{}, false
}

// Removed takes the news that a device is no longer somebody's, if they are of
// any interest here.
func (s *Store) Removed(st person.Statement) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.removed(st.Person, st.Device); known || !st.Removed || s.closed {
		return
	}
	n, seen := 0, false
	for _, x := range s.gone {
		if x.Person == st.Person {
			n++
		}
	}
	for _, g := range s.groups {
		seen = seen || g.Owner == st.Person || slices.ContainsFunc(g.entries, func(e *Entry) bool { return e.Author == st.Person })
	}
	if !seen || n >= 50 {
		return
	}
	s.gone[st.Device] = st
	s.write(line{GoneIs: st.String()})
	s.dropGone()
	s.tell()
}

// dropGone deletes what removed devices wrote after that. What they deleted is taken
// from others again.
func (s *Store) dropGone() {
	type device struct {
		who person.ID
		d   identity.ID
	}
	since := map[device]time.Time{} // zero for those that were not removed
	back := false
	for name, g := range s.groups {
		for _, e := range slices.Clone(g.entries) {
			k := device{e.Author, e.Device}
			at, known := since[k]
			if !known {
				st, _ := s.removed(k.who, k.d)
				at = st.Time
				since[k] = at
			}
			if at.IsZero() || e == g.control || e.Date.Before(at) || s.certifiedAt(e).After(at) || s.drop(e) != nil {
				continue
			}
			if id, ok := (post.Post{Control: e.Control}).Cancels(); ok {
				g.uncancel(id)
				s.forget(name)
				back = true
			}
		}
	}
	if back {
		s.startAgain()
	}
}

// certifiedAt is when the author said that the device is theirs. That can be after it
// was removed, if it was added again.
func (s *Store) certifiedAt(e *Entry) time.Time {
	if e.certified.IsZero() {
		if p, err := s.parse(e.Key); err == nil {
			e.certified = p.Statement.Time
		}
	}
	return e.certified
}

// uncancel finds out again who deleted a post, after one that said so is gone.
func (g *group) uncancel(id string) {
	delete(g.cancelled, id)
	for _, e := range g.entries {
		if x, ok := (post.Post{Control: e.Control}).Cancels(); ok && x == id {
			g.cancel(id, e.Author)
		}
	}
}

func (g *group) cancel(id string, who person.ID) {
	if g.cancelled[id] == nil {
		g.cancelled[id] = map[person.ID]bool{}
	}
	g.cancelled[id][who] = true
}

// goneIn returns the removed devices of those who wrote in a group.
func (s *Store) goneIn(name string) []person.Statement {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groups[name]
	if g == nil {
		return nil
	}
	who := map[person.ID]bool{g.Owner: true}
	for _, e := range g.entries {
		who[e.Author] = true
	}
	var out []person.Statement
	for _, st := range s.gone {
		if who[st.Person] {
			out = append(out, st)
		}
	}
	if s.o.Gone != nil {
		for id := range who {
			out = append(out, s.o.Gone(id)...)
		}
	}
	return out
}

// number returns the next number in a group. The first one comes from the time, so
// that numbers go on rising when the index was lost or the group was away.
func (s *Store) number(g *group) int64 {
	if g.High == 0 {
		return max(1, int64(s.o.Now().Sub(numbersFrom)/time.Minute))
	}
	return g.High + 1
}

var numbersFrom = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// put adds an entry to what is in memory.
func (s *Store) put(e *Entry) {
	g := s.group(e.Group)
	if e.Num == 0 {
		e.Num = s.number(g)
	}
	g.High = max(g.High, e.Num)
	s.entries[e.Key] = e
	s.total += e.Size
	g.entries = append(g.entries, e)
	g.byID[e.ID] = append(g.byID[e.ID], e)
	g.daily[day(e.Author, e.Date)]++
	what, _, _ := strings.Cut(strings.ToLower(e.Control), " ")
	switch what {
	case "newgroup", "rmgroup":
		if e.newer(g.control) {
			g.control = e
		}
	case "cancel":
		if id, ok := (post.Post{Control: e.Control}).Cancels(); ok {
			g.cancel(id, e.Author)
		}
	}
}

// govern makes a control message count.
func (s *Store) govern(g *group, e *Entry, p post.Post) {
	g.Changed = e.Date
	g.Removed = strings.HasPrefix(strings.ToLower(e.Control), "rmgroup")
	if set, err := parseSettings(p.Text); err == nil {
		g.Settings, g.Known = set, true
	}
}

// drop deletes a post here.
func (s *Store) drop(e *Entry) error {
	if s.entries[e.Key] == nil {
		return nil
	}
	if err := s.write(line{Drop: e.Key}); err != nil {
		return err
	}
	delete(s.entries, e.Key)
	s.total -= e.Size
	g := s.groups[e.Group]
	same := func(x *Entry) bool { return x == e }
	g.entries = slices.DeleteFunc(g.entries, same)
	if g.byID[e.ID] = slices.DeleteFunc(g.byID[e.ID], same); len(g.byID[e.ID]) == 0 {
		delete(g.byID, e.ID)
	}
	if err := s.disk.Remove(file(e.Key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// oldest is the date before which posts of a group are not kept.
func (s *Store) oldest(g *group) (time.Time, bool) {
	days := cmp.Or(s.keep[g.Name].Days, g.Settings.Days, DefaultDays)
	if days < 0 {
		return time.Time{}, false
	}
	return s.o.Now().Add(-time.Duration(days) * 24 * time.Hour), true
}

// Expire deletes what is too old. Call it now and then.
func (s *Store) Expire() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	return s.expire()
}

func (s *Store) expire() error {
	var err error
	n := len(s.entries)
	for name := range s.keep {
		g := s.groups[name]
		limit, ok := s.oldest(g)
		if !ok {
			continue
		}
		for _, e := range slices.Clone(g.entries) {
			if e != g.control && e.Date.Before(limit) {
				err = errors.Join(err, s.drop(e))
			}
		}
		for d := range g.daily {
			if d[20:] < limit.Format("20060102") {
				delete(g.daily, d)
			}
		}
	}
	s.shrink()
	if len(s.entries) != n {
		s.tell()
	}
	return err
}

// shrink deletes the oldest posts of all groups if there are too many.
func (s *Store) shrink() {
	if s.o.Limit == nil {
		return
	}
	limit := s.o.Limit()
	if s.total <= limit {
		return
	}
	list := slices.SortedFunc(maps.Values(s.entries), func(x, y *Entry) int { return x.Date.Compare(y.Date) })
	for _, e := range list {
		if s.total <= limit-limit/10 { // some more, so as not to do this for each post
			return
		}
		g := s.groups[e.Group]
		if e == g.control {
			continue
		}
		if s.drop(e) != nil {
			return
		}
		if e.Date.After(g.horizon) {
			g.horizon = e.Date
			s.write(line{Horizon: &horizon{g.Name, g.horizon}})
		}
	}
}

// Offer is what a device is told about a post.
type Offer struct {
	Key  string `json:"key"`
	Size int64  `json:"size"`
}

// after returns what a device may want of a group: the settings, and up to most
// posts that arrived after since. last is where to go on.
func (s *Store) after(name string, since uint64, most int, to Peer) (list []Offer, last uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groups[name]
	if _, ok := s.keep[name]; !ok || g == nil || !to.Own && !g.Member(to.Person) {
		return nil, since
	}
	last = since
	i, _ := slices.BinarySearchFunc(g.entries, since+1, func(e *Entry, n uint64) int { return cmp.Compare(e.Seq, n) })
	if g.control != nil && g.control.Seq > since {
		list = append(list, Offer{g.control.Key, g.control.Size})
	}
	for _, e := range g.entries[i:] {
		if len(list) > most {
			break
		}
		last = e.Seq
		if e != g.control && !slices.Contains(e.Path, Short(to.Device)) {
			list = append(list, Offer{e.Key, e.Size})
		}
	}
	return list, last
}

// lacks returns which offers are of interest.
func (s *Store) lacks(list []Offer) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for _, o := range list {
		if s.entries[o.Key] == nil && o.Size <= post.Most+mostHops*100 {
			out = append(out, o.Key)
		}
	}
	return out
}

// cursor returns what to ask a device for. It only hears of groups that it may
// know about.
func (s *Store) cursor(peer Peer) (c cursor, wanted map[string]uint64, again <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c = s.cursors[peer.Device]
	wanted = map[string]uint64{}
	for name := range s.keep {
		if peer.Own || s.groups[name].Member(peer.Person) {
			wanted[name] = c.Groups[name]
		}
	}
	return c, wanted, s.again
}

// reached notes how far a group was taken from a device. again is what cursor
// returned: if that is out of date, nothing is noted.
func (s *Store) reached(peer identity.ID, epoch, name string, seq uint64, again <-chan struct{}) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if again != (<-chan struct{})(s.again) {
		return errAgain
	}
	c := s.cursors[peer]
	if c.Epoch != epoch || c.Groups == nil {
		c = cursor{Epoch: epoch, Groups: map[string]uint64{}}
	}
	if c.Groups[name] == seq {
		return nil
	}
	c.Groups[name] = seq
	s.cursors[peer] = c
	return s.write(line{Peer: &peer, Cursor: &c})
}

var errAgain = fmt.Errorf("starting again")
