// Package chattest has rooms that are made up, for tests.
package chattest

import (
	"errors"
	"io"
	"slices"
	"strconv"
	"sync"
	"time"

	"personalsync/chat"
	"personalsync/post"
)

// Me is the user.
var Me = chat.Person{ID: "anna", Name: "Anna"}

var errGone = errors.New("that message is gone")

// House keeps all in memory.
type House struct {
	mu    sync.Mutex
	rooms []chat.Room
	said  map[string][]chat.Message
	n     int
	Slow  time.Duration // how long Say takes
}

func New(rooms ...chat.Room) *House {
	return &House{rooms: rooms, said: map[string][]chat.Message{}}
}

// Change changes a room.
func (h *House) Change(room string, f func(*chat.Room)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.rooms {
		if h.rooms[i].ID == room {
			h.rooms[i].People = slices.Clone(h.rooms[i].People)
			f(&h.rooms[i])
		}
	}
}

// Add has somebody say something.
func (h *House) Add(room string, m chat.Message) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.n++
	m.Key, m.Plain = "k"+strconv.Itoa(h.n), m.Text
	m.Mine, m.Time = m.Author == Me, time.Now()
	h.said[room] = append(h.said[room], m)
	return m.Key
}

// Said is all that was said in a room.
func (h *House) Said(room string) []chat.Message {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.said[room])
}

func (h *House) Me() (chat.Person, bool) { return Me, true }

func (h *House) Rooms() []chat.Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.rooms)
}

func (h *House) List(room string) (out []chat.Item) {
	for _, m := range h.Said(room) {
		out = append(out, chat.Item{Key: m.Key})
	}
	return out
}

func (h *House) Message(room, key string) (chat.Message, bool) {
	for _, m := range h.Said(room) {
		if m.Key == key {
			return m, true
		}
	}
	return chat.Message{}, false
}

func (h *House) Say(room, text, answers string, files []post.File) (string, error) {
	time.Sleep(h.Slow)
	if _, ok := h.Message(room, answers); answers != "" && !ok {
		return "", errGone
	}
	m := chat.Message{Author: Me, Text: text, Answers: answers}
	for _, f := range files {
		m.Files = append(m.Files, chat.File{Ref: f.Name, Name: f.Name, Kind: f.Kind, Size: int64(len(f.Data))})
	}
	return h.Add(room, m), nil
}

func (h *House) Unsay(room, key string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	i := slices.IndexFunc(h.said[room], func(m chat.Message) bool { return m.Key == key })
	if i < 0 {
		return errGone
	}
	h.said[room] = slices.Delete(slices.Clone(h.said[room]), i, i+1)
	return nil
}

func (h *House) ReadUpTo(room, key string) error {
	h.Change(room, func(r *chat.Room) { r.Read, r.Unread = key, 0 })
	return nil
}

func (h *House) File(string, io.Writer) error { return errors.New("there are no files") }
func (h *House) Look(string) ([]byte, error)  { return nil, errors.New("there are no files") }
func (h *House) Changed() []<-chan struct{}   { return nil }
