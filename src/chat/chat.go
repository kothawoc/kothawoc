// Package chat is what programs for conversations see of this one: rooms with
// messages in them, whatever protocol they speak. A conversation with a friend is a
// room, and so is a group.
package chat

import (
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"personalsync/post"
)

// User is the name to log in with.
const User = "me"

type Person struct {
	ID, Name string
}

type Room struct {
	ID       string // of letters, digits, points and lines
	Name     string
	About    string
	Direct   bool // with one friend, who is the first of People
	People   []Person
	MayWrite bool
	Online   bool // a device of the friend has a link here
	Owner    bool // the user may delete what others wrote
	Unread   int
	Read     string // the key of the last message that the user has read, or ""
}

type File struct {
	Ref, Name, Kind string
	Size            int64
	Picture         bool // that House.Look can show
}

type Message struct {
	Key     string
	Author  Person
	Mine    bool
	Text    string // in Markdown
	HTML    string // "" if that would be no different
	Plain   string // without the marks
	Time    time.Time
	Answers string // the key of another
	Files   []File // as many as are here as a whole, in order
}

// Item names a message. Posts is different when more files of it have come.
type Item struct {
	Key   string
	Posts int
}

// House is where the rooms are.
type House interface {
	Me() (Person, bool)
	Rooms() []Room
	// List has the messages of a room, in order.
	List(room string) []Item
	Message(room, key string) (Message, bool)
	Say(room, text, answers string, files []post.File) (key string, err error)
	Unsay(room, key string) error
	ReadUpTo(room, key string) error
	File(ref string, w io.Writer) error
	Look(ref string) ([]byte, error) // a picture, as JPEG
	// Changed returns channels; one of them is closed when something is different.
	Changed() []<-chan struct{}
}

// What happened in a room.
const (
	Text    = -1 // a message, without its files
	Gone    = -2 // it was deleted
	Changed = -3 // the room itself, or what was read
	Joined  = -4
	Left    = -5
)

// Name is one for an event about a message, without spaces.
func Name(key string, what int) string {
	if what >= 0 {
		return key + "-" + strconv.Itoa(what)
	}
	return key
}

// GoneName is one for its deletion.
func GoneName(key string, what int) string { return "gone-" + Name(key, what) }

// ParseName is the reverse; key is "" if that is not one of a message.
func ParseName(name string) (key string, what int) {
	key, n, file := strings.Cut(name, "-")
	if !file {
		return key, Text
	}
	what, err := strconv.Atoi(n)
	if err != nil || what < 0 {
		return "", 0
	}
	return key, what
}

// Event is one thing that happened. What is 0 or more for a file of the message.
type Event struct {
	Pos  int
	Key  string
	What int
	Of   int    // for Gone: the What of the event that it is about
	By   Person // for Gone: who wrote it
}

// Message says whether it is a message or a file, and not only something about the room.
func (e Event) Message() bool { return e.What == Text || e.What >= 0 }

// mostOld is how many messages of each room there are from before the start.
const mostOld = 2000

// lookAgain is for what Changed does not tell, such as who is online.
const lookAgain = 30 * time.Second

// Log is a room with all that happened in it since a program first asked. What was
// there before comes first.
type Log struct {
	Room
	Events []Event
	Former []Person       // who was among People before
	seen   map[string]int // Item.Posts
	files  map[string]int // how many were told of
	first  map[string]int // What of a message's first event
	by     map[string]Person
	gone   bool
}

// First says which event stands for a message when another answers it.
func (l *Log) First(key string) (what int, ok bool) { what, ok = l.first[key]; return }

// Last is the same for its last one, such as a file.
func (l *Log) Last(key string) (what int, ok bool) {
	for _, e := range slices.Backward(l.Events) {
		if e.Key == key && e.Message() {
			return e.What, true
		}
	}
	return 0, false
}

// Latest is where the last n messages begin in Events.
func (l *Log) Latest(n int) int {
	for i, e := range slices.Backward(l.Events) {
		if n <= 0 {
			return i + 1
		}
		if e.Message() {
			n--
		}
	}
	return 0
}

// Stream puts everything in one order, which programs need and the messages of
// several devices do not have.
type Stream struct {
	House House
	mu    sync.Mutex
	pos   int
	logs  map[string]*Log
	order []string
	wake  chan struct{}
}

func NewStream(h House) *Stream {
	return &Stream{House: h, logs: map[string]*Log{}, wake: make(chan struct{})}
}

// Run keeps it up to date until done is closed.
func (s *Stream) Run(done <-chan struct{}) {
	for {
		l := s.House.Changed() // before looking, so that nothing is missed
		for len(l) < 2 {
			l = append(l, nil)
		}
		s.Refresh()
		select {
		case <-done:
			return
		case <-l[0]:
		case <-l[1]:
		case <-time.After(lookAgain):
		}
		select { // several changes often come together
		case <-done:
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Refresh looks for news.
func (s *Stream) Refresh() {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.pos
	there := map[string]bool{}
	for _, r := range s.House.Rooms() {
		there[r.ID] = true
		l := s.logs[r.ID]
		fresh := l == nil
		if fresh || l.gone {
			if fresh {
				l = &Log{seen: map[string]int{}, files: map[string]int{}, first: map[string]int{}, by: map[string]Person{}}
				s.logs[r.ID] = l
				s.order = append(s.order, r.ID)
			}
			l.set(r)
			l.gone = false
			if !fresh {
				s.add(l, "", Joined)
			}
		}
		list := s.House.List(r.ID)
		if fresh && len(list) > mostOld {
			for _, x := range list[:len(list)-mostOld] {
				l.seen[x.Key] = -1 // too old, and not told of
			}
			list = list[len(list)-mostOld:]
		}
		now := make(map[string]bool, len(list))
		for _, x := range list {
			k := x.Key
			now[k] = true
			posts, known := l.seen[k]
			if known && (posts == x.Posts || posts < 0) {
				continue
			}
			m, ok := s.House.Message(r.ID, k)
			if !ok {
				continue
			}
			if !known && m.Text != "" {
				s.add(l, k, Text)
			}
			l.seen[k], l.by[k] = x.Posts, m.Author
			for ; l.files[k] < len(m.Files); l.files[k]++ {
				s.add(l, k, l.files[k])
			}
		}
		if !fresh && len(l.seen) > len(now) {
			for k := range l.seen {
				if !now[k] {
					if l.first[k] == Text {
						s.addGone(l, k, Text)
					}
					for i := range l.files[k] {
						s.addGone(l, k, i)
					}
					delete(l.seen, k)
					delete(l.files, k)
					delete(l.by, k)
				}
			}
		}
		if fresh {
			s.add(l, "", Joined)
		} else if !same(l.Room, r) {
			l.set(r)
			s.add(l, "", Changed)
		}
	}
	for id, l := range s.logs {
		if !there[id] && !l.gone {
			l.gone = true
			s.add(l, "", Left)
		}
	}
	if s.pos != before {
		close(s.wake)
		s.wake = make(chan struct{})
	}
}

func (l *Log) set(r Room) {
	var former []Person
	for _, p := range append(slices.Clone(l.Former), l.People...) {
		is := func(q Person) bool { return q.ID == p.ID }
		if !slices.ContainsFunc(r.People, is) && !slices.ContainsFunc(former, is) {
			former = append(former, p)
		}
	}
	l.Room, l.Former = r, former
}

func same(a, b Room) bool {
	if len(a.People) != len(b.People) {
		return false
	}
	for i := range a.People {
		if a.People[i] != b.People[i] {
			return false
		}
	}
	return a.Name == b.Name && a.About == b.About && a.MayWrite == b.MayWrite && a.Owner == b.Owner && a.Online == b.Online && a.Read == b.Read && a.Unread == b.Unread
}

func (s *Stream) add(l *Log, key string, what int) {
	s.pos++
	l.Events = append(l.Events, Event{Pos: s.pos, Key: key, What: what})
	if _, known := l.first[key]; !known && (what == Text || what >= 0) {
		l.first[key] = what
	}
}

// addGone tells that an event of a message is no more.
func (s *Stream) addGone(l *Log, key string, of int) {
	s.pos++
	l.Events = append(l.Events, Event{Pos: s.pos, Key: key, What: Gone, Of: of, By: l.by[key]})
}

// Look calls f with all rooms and the position, and returns a channel that is closed
// when there is more. f must not keep them, only what Copy gives.
func (s *Stream) Look(f func(logs []*Log, pos int)) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := make([]*Log, 0, len(s.order))
	for _, id := range s.order {
		l = append(l, s.logs[id])
	}
	f(l, s.pos)
	return s.wake
}

// Here says whether the user is in the room now.
func (l *Log) Here() bool { return !l.gone }

// Log returns a copy of one room's log.
func (s *Stream) Log(room string) (Log, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.logs[room]
	if l == nil || l.gone {
		return Log{}, false
	}
	return l.Copy(), true
}

// Copy can be kept.
func (l *Log) Copy() Log {
	c := *l
	c.first, c.seen, c.files, c.by = maps.Clone(l.first), nil, nil, nil
	return c
}
