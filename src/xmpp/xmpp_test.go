package xmpp

import (
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"kothawoc/chat"
	"kothawoc/chat/chattest"
)

var (
	ben    = chat.Person{ID: "ben", Name: "Ben"}
	carla  = chat.Person{ID: "carla", Name: "Carla"}
	garden = chat.Room{ID: "g-garden", Name: "Garden", People: []chat.Person{ben, carla}, MayWrite: true}
	talk   = chat.Room{ID: "p-ben", Name: "Ben", Direct: true, People: []chat.Person{ben}, MayWrite: true}
)

const gardenJID = "g-garden@groups.localhost"

type client struct {
	t *testing.T
	net.Conn
	got string
}

func (c *client) send(s string, a ...any) {
	c.t.Helper()
	if _, err := fmt.Fprintf(c, s, a...); err != nil {
		c.t.Fatal(err)
	}
}

// until returns what came up to a match.
func (c *client) until(re string) string {
	c.t.Helper()
	x, b := regexp.MustCompile("(?s)"+re), make([]byte, 1<<16)
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		if i := x.FindStringIndex(c.got); i != nil {
			s := c.got[:i[1]]
			c.got = c.got[i[1]:]
			return s
		}
		n, err := c.Read(b)
		if err != nil {
			c.t.Fatalf("waiting for %s: %v, got %s", re, err, c.got)
		}
		c.got += string(b[:n])
	}
}

// start has a server, and a program that logged in.
func start(t *testing.T, h *chattest.House) (*Server, *client) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s, done, ended := &Server{Stream: chat.NewStream(h), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, make(chan struct{}), make(chan struct{})
	go func() { s.Serve(ln, "pass", done); close(ended) }()
	t.Cleanup(func() { close(done); <-ended })
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	c := &client{t: t, Conn: conn}
	const head = "<stream:stream to='localhost' xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams' version='1.0'>"
	c.send(head)
	c.until("</stream:features>")
	c.send("<auth xmlns='%s' mechanism='PLAIN'>%s</auth>", saslNS, base64.StdEncoding.EncodeToString([]byte("\x00me\x00pass")))
	c.until("<success[^>]*>")
	c.send(head)
	c.until("</stream:features>")
	c.send("<iq type='set' id='b'><bind xmlns='urn:ietf:params:xml:ns:xmpp-bind'><resource>desk</resource></bind></iq><presence/>")
	c.until("</bind></iq>")
	c.until("<presence from='me@localhost/desk' to='me@localhost/desk'/>")
	return s, c
}

// enter goes into the garden, and returns what comes.
func (c *client) enter(more string) string {
	c.t.Helper()
	c.send("<presence to='%s/Anna'><x xmlns='%s'>%s</x></presence>", gardenJID, mucNS, more)
	return c.until("<subject>.*?</message>")
}

// What is meant for one person in a room must not reach all of them.
func TestPrivateInRoom(t *testing.T) {
	h := chattest.New(garden)
	_, c := start(t, h)
	c.enter("")
	c.send("<message to='%s/Ben' type='chat' id='1'><body>secret</body></message>", gardenJID)
	c.until("type='error' from='" + gardenJID + "/Ben'[^>]*id='1'")
	c.send("<message to='%s' type='chat' id='2'><body>secret</body></message>", gardenJID)
	c.until("type='error'[^>]*id='2'")
	c.send("<message to='%s' type='groupchat' id='3'><body>for all \t  \t\t\t\t</body><origin-id xmlns='urn:xmpp:sid:0' id='o3'/></message>", gardenJID)
	c.until("id='3'><body>for all</body>.*<origin-id xmlns='urn:xmpp:sid:0' id='o3'/>") // XEP-0359: it has to be kept
	if l := h.Said(garden.ID); len(l) != 1 || l[0].Text != "for all" {
		t.Error(l)
	}
}

// A message and its files are several for programs, and all of them have to go.
func TestDeletedWithFiles(t *testing.T) {
	h := chattest.New(garden)
	key := h.Add(garden.ID, chat.Message{Author: ben, Text: "look", Files: []chat.File{{Ref: "1", Name: "a"}, {Ref: "2", Name: "b"}}})
	s, c := start(t, h)
	c.enter("")
	h.Unsay(garden.ID, key)
	s.Stream.Refresh()
	for _, id := range []string{key, key + "-0", key + "-1"} {
		c.until("<retract [^>]*id='" + id + "'")
	}
}

// Other events, such as that something was read, do not count as messages.
func TestHistoryOnEntering(t *testing.T) {
	h := chattest.New(garden)
	s, c := start(t, h)
	for range 30 {
		h.Add(garden.ID, chat.Message{Author: ben, Text: "hello"})
		h.Change(garden.ID, func(r *chat.Room) { r.Unread++ })
		s.Stream.Refresh()
	}
	if s := c.enter(""); strings.Count(s, "<body>hello</body>") != 30 {
		t.Error(strings.Count(s, "<body>"))
	}
	if s := c.enter("<history maxstanzas='5'/>"); strings.Count(s, "<body>hello</body>") != 5 {
		t.Error(strings.Count(s, "<body>"))
	}
}

func TestPeopleInRoom(t *testing.T) {
	h := chattest.New(garden)
	s, c := start(t, h)
	c.enter("")
	h.Change(garden.ID, func(r *chat.Room) { r.People = []chat.Person{{ID: "ben", Name: "Benjamin"}} })
	s.Stream.Refresh()
	h.Add(garden.ID, chat.Message{Author: ben, Text: "end"})
	s.Stream.Refresh()
	got := c.until("<body>end</body>")
	for _, x := range []string{
		"<presence from='" + gardenJID + "/Ben' to='me@localhost/desk' type='unavailable'>", "nick='Benjamin'/><status code='303'/>",
		"<presence from='" + gardenJID + "/Benjamin' to='me@localhost/desk'>",
		"<presence from='" + gardenJID + "/Carla' to='me@localhost/desk' type='unavailable'>",
	} {
		if !strings.Contains(got, x) {
			t.Error("without", x, got)
		}
	}
	h.Change(garden.ID, func(r *chat.Room) { r.About = "about roses" })
	s.Stream.Refresh()
	c.until("<subject>about roses</subject>")
	// Somebody with the user's name makes that longer, in the room too.
	h.Change(garden.ID, func(r *chat.Room) { r.People = append(r.People, chat.Person{ID: "anna2", Name: "Anna"}) })
	s.Stream.Refresh()
	c.until("/Anna' to='me@localhost/desk' type='unavailable'>.*nick='Anna anna'/><status code='303'/><status code='110'/>")
	c.until("/Anna anna' to='me@localhost/desk'>.*<status code='110'/>")
}

func TestManyFiles(t *testing.T) {
	h := chattest.New(talk)
	_, c := start(t, h)
	for range mostSlot + 2 {
		c.send("<iq type='get' id='u' to='upload.localhost'><request xmlns='%s' filename='x' size='1'/></iq>", uploadNS)
		s := c.until("id='u'.*?</iq>")
		put := regexp.MustCompile("<put url='([^']*)'").FindStringSubmatch(s)
		if put == nil {
			t.Fatal(len(h.Said(talk.ID)), s)
		}
		r, _ := http.NewRequest("PUT", put[1], strings.NewReader("1"))
		a, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		a.Body.Close()
		c.send("<message to='p-ben@localhost' type='chat' id='m'><body>%s</body></message><iq type='get' id='p'><ping xmlns='urn:xmpp:ping'/></iq>", put[1])
		c.until("id='p'")
	}
	if n := len(h.Said(talk.ID)); n != mostSlot+2 {
		t.Error(n)
	}
}

// Programs ask this to find out whether they are still in a room (XEP-0410).
func TestStillInRoom(t *testing.T) {
	_, c := start(t, chattest.New(garden))
	ping := "<iq type='get' id='p' to='" + gardenJID + "/Anna'><ping xmlns='urn:xmpp:ping'/></iq>"
	c.send("%s", ping)
	c.until("type='error' id='p'.*<not-acceptable ")
	c.enter("")
	c.send("%s", ping)
	c.until("type='result' id='p'")
}

// Programs only believe the writer that a message is to go.
func TestWhoDeleted(t *testing.T) {
	h := chattest.New(garden, talk)
	s, c := start(t, h)
	c.send("<iq type='set' id='c'><enable xmlns='%s'/></iq>", carbonNS)
	c.until("id='c'")
	c.enter("")
	in := h.Add(garden.ID, chat.Message{Author: ben, Text: "one"})
	his := h.Add(talk.ID, chat.Message{Author: ben, Text: "two"})
	mine := h.Add(talk.ID, chat.Message{Author: chattest.Me, Text: "three"})
	s.Stream.Refresh()
	c.until("three</body>.*?</message>")
	h.Unsay(garden.ID, in)
	s.Stream.Refresh()
	c.until("from='" + gardenJID + "/Ben' [^>]*><retract [^>]*id='" + in + "'")
	h.Unsay(talk.ID, his)
	s.Stream.Refresh()
	c.until("from='p-ben@localhost/kothawoc' to='me@localhost/desk' [^>]*><retract [^>]*id='" + his + "'")
	h.Unsay(talk.ID, mine)
	s.Stream.Refresh()
	c.until("<sent .*from='me@localhost/desk' to='p-ben@localhost' [^>]*><retract [^>]*id='" + mine + "'")

	// The program that deletes it knows already.
	c.send("<message to='p-ben@localhost' type='chat' id='m1'><body>four</body></message><message to='p-ben@localhost' type='chat' id='m2'><retract xmlns='%s' id='m1'/></message><iq type='get' id='p'><ping xmlns='urn:xmpp:ping'/></iq>", retractNS)
	c.until("id='p'")
	h.Add(talk.ID, chat.Message{Author: ben, Text: "five"})
	s.Stream.Refresh()
	if s := c.until("five"); strings.Contains(s, "<retract") {
		t.Error(s)
	}
}

// After a restart the IDs that programs gave are not known any more.
func TestAnswerToUnknown(t *testing.T) {
	h := chattest.New(talk)
	_, c := start(t, h)
	c.send("<message to='p-ben@localhost' type='chat' id='1'><body>&gt; old\nnew</body><reply xmlns='%s' id='unknown'/><fallback xmlns='urn:xmpp:fallback:0' for='%s'><body start='0' end='6'/></fallback></message><iq type='get' id='p'><ping xmlns='urn:xmpp:ping'/></iq>", replyNS, replyNS)
	c.until("id='p'")
	if l := h.Said(talk.ID); len(l) != 1 || l[0].Answers != "" || l[0].Text != "> old\nnew" {
		t.Error(l)
	}
}
