package matrix

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"personalsync/chat"
	"personalsync/chat/chattest"
	"personalsync/post"
)

var (
	ben    = chat.Person{ID: "ben", Name: "Ben"}
	carla  = chat.Person{ID: "carla", Name: "Carla"}
	garden = chat.Room{ID: "g-garden", Name: "Garden", People: []chat.Person{ben, carla}, MayWrite: true}
)

var gardenPath = "/client/v3/rooms/" + roomID(garden.ID)

type client struct {
	t     *testing.T
	s     *Server
	base  string
	since string
}

func start(t *testing.T, h *chattest.House) *client {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s, done, ended := &Server{Stream: chat.NewStream(h), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, make(chan struct{}), make(chan struct{})
	c := &client{t: t, s: s, base: "http://" + ln.Addr().String() + "/_matrix"}
	go func() { s.Serve(ln, "pass", done); close(ended) }()
	t.Cleanup(func() { close(done); <-ended })
	var v any
	for c.do("GET", "/client/versions", "", &v) != 200 { // it has begun
	}
	return c
}

func (c *client) do(method, path, body string, out any) int {
	r, err := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if err != nil {
		c.t.Error(err)
		return 0
	}
	r.Header.Set("Authorization", "Bearer "+(&Server{pass: "pass"}).sign("desk")+".desk")
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		c.t.Error(err)
		return 0
	}
	defer a.Body.Close()
	if err := json.NewDecoder(a.Body).Decode(out); err != nil {
		c.t.Error(err)
	}
	return a.StatusCode
}

type event struct {
	ID      string `json:"event_id"`
	Type    string
	Key     string `json:"state_key"`
	Sender  string
	Redacts string
	Content map[string]any
}

type events struct{ Events []event }

// sync returns what is new in the garden.
func (c *client) sync() (state, timeline []event) {
	c.t.Helper()
	var a struct {
		Next  string `json:"next_batch"`
		Rooms struct {
			Join map[string]struct{ State, Timeline events }
		}
	}
	c.do("GET", "/client/v3/sync?since="+c.since, "", &a)
	c.since = a.Next
	r := a.Rooms.Join[roomID(garden.ID)]
	return r.State.Events, r.Timeline.Events
}

// A message and its files are several for programs, and all of them have to go.
func TestDeletedWithFiles(t *testing.T) {
	h := chattest.New(garden)
	key := h.Add(garden.ID, chat.Message{Author: ben, Text: "look", Files: []chat.File{{Ref: "1", Name: "a"}, {Ref: "2", Name: "b"}}})
	c := start(t, h)
	if _, l := c.sync(); len(l) != 3 {
		t.Fatal(l)
	}
	h.Unsay(garden.ID, key)
	c.s.Stream.Refresh()
	gone, ids := map[string]bool{}, map[string]bool{}
	_, l := c.sync()
	for _, e := range l {
		gone[e.Redacts], ids[e.ID] = true, true
		if e.Sender != userID(ben.ID) {
			t.Error("deleted by", e.Sender)
		}
	}
	if !gone["$"+key] || !gone["$"+key+"-0"] || !gone["$"+key+"-1"] || len(ids) != 3 {
		t.Error(l)
	}
}

// Other events, such as that something was read, do not count as messages.
func TestFirstMessages(t *testing.T) {
	h := chattest.New(garden)
	c := start(t, h)
	c.sync()
	h.Add(garden.ID, chat.Message{Author: ben, Text: "hello"})
	for range 30 {
		h.Change(garden.ID, func(r *chat.Room) { r.Unread++ })
		c.s.Stream.Refresh()
	}
	c.since = ""
	if _, l := c.sync(); len(l) != 1 {
		t.Error(l)
	}
}

func TestPeopleWhoLeft(t *testing.T) {
	h := chattest.New(garden)
	c := start(t, h)
	c.sync()
	is := func(want string) {
		t.Helper()
		c.s.Stream.Refresh()
		l, _ := c.sync()
		for _, e := range l {
			if e.Type == "m.room.member" && e.Key == userID(carla.ID) && e.Content["membership"] == want {
				return
			}
		}
		t.Error("not", want, l)
	}
	h.Change(garden.ID, func(r *chat.Room) { r.People = []chat.Person{ben} })
	is("leave")
	h.Change(garden.ID, func(r *chat.Room) { r.People = []chat.Person{ben, carla} })
	is("join")
}

func TestManyFiles(t *testing.T) {
	h := chattest.New(garden)
	c := start(t, h)
	c.sync()
	c.s.mu.Lock()
	for _, id := range []string{"a", "b"} {
		c.s.uploads[id] = upload{File: post.File{Name: id, Data: make([]byte, mostUpload)}, at: time.Now()}
	}
	c.s.mu.Unlock()
	var a map[string]any
	if n := c.do("POST", "/media/v3/upload", "1", &a); n != 429 {
		t.Error("too much is waiting", n)
	}
	if n := c.do("PUT", gardenPath+"/send/m.room.message/1", `{"msgtype":"m.file","body":"a","url":"mxc://`+Domain+`/a"}`, &a); n != 200 {
		t.Fatal(a)
	}
	if n := c.do("POST", "/media/v3/upload", "1", &a); n != 200 {
		t.Error("what was sent is still in the way", n, a)
	}
}

// Programs send again what was not answered in time.
func TestSentAgain(t *testing.T) {
	h := chattest.New(garden)
	h.Slow = 200 * time.Millisecond
	c := start(t, h)
	c.sync()
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			var a any
			if n := c.do("PUT", gardenPath+"/send/m.room.message/1", `{"msgtype":"m.text","body":"once"}`, &a); n != 200 {
				t.Error(a)
			}
		})
	}
	wg.Wait()
	if l := h.Said(garden.ID); len(l) != 1 {
		t.Error(l)
	}
}

// The key of a setting may be empty, with a stroke before it or not.
func TestSetting(t *testing.T) {
	c := start(t, chattest.New(garden))
	c.sync()
	for _, p := range []string{"", "/"} {
		var a map[string]any
		if n := c.do("GET", gardenPath+"/state/m.room.name"+p, "", &a); n != 200 || a["name"] != "Garden" {
			t.Error(p, n, a)
		}
	}
}

// A message with a file is two for programs, which may delete both.
func TestDeletedTwice(t *testing.T) {
	h := chattest.New(garden)
	key := h.Add(garden.ID, chat.Message{Author: chattest.Me, Text: "look", Files: []chat.File{{Ref: "1", Name: "a"}}})
	c := start(t, h)
	c.sync()
	for _, id := range []string{"$" + key, "$" + key + "-0"} {
		var a any
		if n := c.do("PUT", gardenPath+"/redact/"+id+"/"+id, "{}", &a); n != 200 {
			t.Error(n, a)
		}
	}
	var a any
	if n := c.do("PUT", gardenPath+"/redact/$other/1", "{}", &a); n != 403 {
		t.Error(n, a)
	}
}

func TestContext(t *testing.T) {
	h := chattest.New(garden)
	key := ""
	for range 3 {
		key = h.Add(garden.ID, chat.Message{Author: ben, Text: "hello"})
	}
	c := start(t, h)
	c.sync()
	var a struct {
		Before []event `json:"events_before"`
	}
	if c.do("GET", gardenPath+"/context/$"+key, "", &a); len(a.Before) != 2 {
		t.Error(a)
	}
}

// What is stored already can change, even if there is no space for more.
func TestStoredFull(t *testing.T) {
	c := start(t, chattest.New(garden))
	c.s.change("desk", func(k *Kept) {
		for i := range mostKeptIn {
			k.Data["\x00"+strconv.Itoa(i)] = json.RawMessage("1")
		}
	})
	var a any
	c.do("PUT", "/client/v3/user/me/account_data/7", "2", &a)
	if c.do("GET", "/client/v3/user/me/account_data/7", "", &a); a != 2.0 {
		t.Error(a)
	}
	if n := c.do("PUT", "/client/v3/user/me/account_data/new", "2", &a); n == 200 {
		t.Error("said to be stored, but was not")
	}
}
