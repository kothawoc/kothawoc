package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"personalsync/news"
	"personalsync/post"
)

// matrixClient is a program as simple as can be.
type matrixClient struct {
	t                  *testing.T
	base, token, since string
}

func (c *matrixClient) raw(method, path, kind string, body []byte) (int, []byte) {
	c.t.Helper()
	r, err := http.NewRequest(method, c.base+"/_matrix"+path, bytes.NewReader(body))
	ok(c.t, err)
	r.Header.Set("Authorization", "Bearer "+c.token)
	r.Header.Set("Content-Type", kind)
	a, err := http.DefaultClient.Do(r)
	ok(c.t, err)
	defer a.Body.Close()
	b, err := io.ReadAll(a.Body)
	ok(c.t, err)
	return a.StatusCode, b
}

func (c *matrixClient) do(method, path string, in any, out any) int {
	c.t.Helper()
	b, _ := json.Marshal(in)
	n, a := c.raw(method, path, "application/json", b)
	if out != nil {
		if err := json.Unmarshal(a, out); err != nil || n != 200 {
			c.t.Fatalf("%s %s: %d %s", method, path, n, a)
		}
	}
	return n
}

type matrixEvent struct {
	ID       string `json:"event_id"`
	Type     string
	Sender   string
	Redacts  string
	Content  map[string]any
	Unsigned struct {
		Txn string `json:"transaction_id"`
	}
}

type matrixRoom struct {
	State    struct{ Events []matrixEvent }
	Timeline struct {
		Events  []matrixEvent
		Limited bool
		Prev    string `json:"prev_batch"`
	}
	Unread struct {
		N int `json:"notification_count"`
	} `json:"unread_notifications"`
}

func (c *matrixClient) sync(wait int) map[string]matrixRoom {
	c.t.Helper()
	var a struct {
		Next  string `json:"next_batch"`
		Rooms struct{ Join map[string]matrixRoom }
	}
	c.do("GET", fmt.Sprintf("/client/v3/sync?since=%s&timeout=%d", c.since, wait), nil, &a)
	c.since = a.Next
	return a.Rooms.Join
}

// next waits for something in a room.
func (c *matrixClient) next(room string) matrixEvent {
	c.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		if l := c.sync(5000)[room].Timeline.Events; len(l) > 0 {
			return l[0]
		}
	}
	c.t.Fatal("nothing came in ", room)
	return matrixEvent{}
}

func (c *matrixClient) send(room, txn string, content map[string]any) string {
	c.t.Helper()
	var a struct {
		ID string `json:"event_id"`
	}
	c.do("PUT", "/client/v3/rooms/"+url.PathEscape(room)+"/send/m.room.message/"+txn, content, &a)
	return a.ID
}

func TestMatrix(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	ben.say(anna.me(), "**old** one")
	until(t, "arrived", func() bool { return anna.talkOf(ben.me()) == "**old** one" })
	group := anna.create(Request{Name: "Garden", Kind: news.Public, Posting: news.Everyone})
	anna.post(group, "# Roses\nred", "")

	anna.o.Matrix = "127.0.0.1:0" // the usual one may be in use here
	ok(t, anna.SetFeature("matrix", true))
	c := &matrixClient{t: t}
	for _, s := range anna.state().Services {
		if s.Name == "matrix" {
			c.base = "http://" + s.Addr
		}
	}
	pass, err := anna.Profile.AppPassword()
	ok(t, err)
	if n := c.do("GET", "/client/v3/sync", nil, nil); n != 401 {
		t.Error("without logging in", n)
	}
	login := func(pass string) map[string]any {
		return map[string]any{"type": "m.login.password", "identifier": map[string]string{"type": "m.id.user", "user": "me"}, "password": pass}
	}
	if n := c.do("POST", "/client/v3/login", login("wrong"), nil); n != 403 {
		t.Error("wrong password", n)
	}
	var in struct {
		User  string `json:"user_id"`
		Token string `json:"access_token"`
	}
	c.do("POST", "/client/v3/login", login(pass), &in)
	c.token = in.Token

	talk, garden := "!p-"+ben.me().String()+":"+post.Domain, "!g-"+group+":"+post.Domain
	all := c.sync(0)
	if r := all[talk]; len(all) != 2 || r.Unread.N != 1 || len(r.Timeline.Events) != 1 || r.Timeline.Events[0].Content["body"] != "old one" ||
		!strings.Contains(r.Timeline.Events[0].Content["formatted_body"].(string), "<b>old</b>") || r.Timeline.Events[0].Sender != "@"+ben.me().String()+":"+post.Domain {
		t.Fatalf("%+v", all)
	}
	named := false
	for _, e := range all[garden].State.Events {
		named = named || e.Type == "m.room.name" && e.Content["name"] == "Garden"
	}
	if r := all[garden]; !named || len(r.Timeline.Events) != 1 || r.Unread.N != 0 {
		t.Errorf("%+v", r)
	}

	// Reading, answering, and the same once more as after a lost connection.
	old := all[talk].Timeline.Events[0].ID
	c.do("POST", "/client/v3/rooms/"+url.PathEscape(talk)+"/receipt/m.read/"+old, map[string]any{}, nil)
	if n, _ := anna.talkState(ben.me()); n != 0 {
		t.Error("still unread")
	}
	answer := map[string]any{"msgtype": "m.text", "body": "*new*", "m.relates_to": map[string]any{"m.in_reply_to": map[string]string{"event_id": old}}}
	id := c.send(talk, "t1", answer)
	if again := c.send(talk, "t1", answer); again != id {
		t.Error("sent twice")
	}
	until(t, "answered", func() bool {
		m := ben.messages(anna.me())
		return len(m) == 2 && m[1].Text == "*new*" && m[1].Answers == m[0].Key
	})
	if e := c.next(talk); e.ID != id || e.Unsigned.Txn != "t1" {
		t.Errorf("%+v", e)
	}
	// What comes while it waits, and is deleted again.
	ben.say(anna.me(), "quick")
	e := c.next(talk)
	if e.Content["body"] != "quick" {
		t.Errorf("%+v", e)
	}
	ok(t, ben.unsay(anna.me(), ben.messages(anna.me())[2].Key))
	if x := c.next(talk); x.Type != "m.room.redaction" || x.Redacts != e.ID {
		t.Errorf("%+v", x)
	}

	// A file each way.
	data := noise(300_000)
	n, b := c.raw("POST", "/media/v3/upload?filename=x.bin", "application/octet-stream", data)
	var up struct {
		URI string `json:"content_uri"`
	}
	if ok(t, json.Unmarshal(b, &up)); n != 200 {
		t.Fatal(string(b))
	}
	id = c.send(talk, "t2", map[string]any{"msgtype": "m.file", "body": "x.bin", "url": up.URI})
	until(t, "file", func() bool {
		m := ben.messages(anna.me())
		return len(m) == 3 && len(m[2].Files) == 1 && bytes.Equal(ben.kept(m[2].Files[0]), data)
	})
	e = c.next(talk)
	u, _ := e.Content["url"].(string)
	if e.ID != id || e.Content["msgtype"] != "m.file" {
		t.Errorf("%+v", e)
	}
	path := "/client/v1/media/download/" + strings.TrimPrefix(u, "mxc://")
	if _, b := c.raw("GET", path, "", nil); !bytes.Equal(b, data) {
		t.Error("the file is another one")
	}
	if n, _ := (&matrixClient{t: t, base: c.base}).raw("GET", path, "", nil); n != 401 {
		t.Error("a file without logging in")
	}

	// A group, and older messages.
	c.send(garden, "t3", map[string]any{"msgtype": "m.text", "body": "tulips"})
	until(t, "posted", func() bool { return strings.Contains(anna.reads(), "tulips") })
	var page struct{ Chunk []matrixEvent }
	c.do("GET", "/client/v3/rooms/"+url.PathEscape(talk)+"/messages?dir=b&limit=100", nil, &page)
	if l := page.Chunk; len(l) != 5 || l[4].ID != old || l[2].Content["body"] != nil {
		t.Errorf("%+v", l)
	}
	if c.do("PUT", "/client/v3/rooms/"+url.PathEscape("!g-other:"+post.Domain)+"/send/m.room.message/t4", answer, nil) != 403 {
		t.Error("wrote in a group that is not there")
	}
}
