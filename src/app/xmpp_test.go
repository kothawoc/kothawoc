package app

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"personalsync/news"
)

// xmppClient is a program as simple as can be: it sends text, and waits for some.
type xmppClient struct {
	t *testing.T
	net.Conn
	got string
}

func (c *xmppClient) send(s string, a ...any) {
	c.t.Helper()
	_, err := fmt.Fprintf(c, s, a...)
	ok(c.t, err)
}

// until returns what came up to a match, which is taken out.
func (c *xmppClient) until(re string) string {
	c.t.Helper()
	x := regexp.MustCompile("(?s)" + re)
	b := make([]byte, 1<<16)
	c.SetReadDeadline(time.Now().Add(15 * time.Second))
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

func (c *xmppClient) login(pass string) {
	c.t.Helper()
	c.send("<?xml version='1.0'?><stream:stream to='localhost' xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams' version='1.0'>")
	c.until("</stream:features>")
	c.send("<auth xmlns='urn:ietf:params:xml:ns:xmpp-sasl' mechanism='PLAIN'>%s</auth>", base64.StdEncoding.EncodeToString([]byte("\x00me\x00"+pass)))
}

func (c *xmppClient) bind(name string) {
	c.t.Helper()
	c.until("<success[^>]*>")
	c.send("<stream:stream to='localhost' xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams' version='1.0'>")
	c.until("</stream:features>")
	c.send("<iq type='set' id='b'><bind xmlns='urn:ietf:params:xml:ns:xmpp-bind'><resource>%s</resource></bind></iq>", name)
	c.until("<jid>me@localhost/" + name + "</jid></bind></iq>")
}

func TestXMPP(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	ben.say(anna.me(), "**old** & gone")
	until(t, "arrived", func() bool { return len(anna.messages(ben.me())) == 1 })
	group := anna.create(Request{Name: "Garden", Kind: news.Public, Posting: news.Everyone})
	anna.post(group, "# Roses\nred", "")
	anna.o.XMPP = "127.0.0.1:0" // the usual one may be in use here
	ok(t, anna.SetFeature("xmpp", true))
	addr := ""
	for _, s := range anna.state().Services {
		if s.Name == "xmpp" {
			addr = s.Addr
		}
	}
	pass, err := anna.Profile.AppPassword()
	ok(t, err)
	dial := func() *xmppClient {
		c, err := net.Dial("tcp", addr)
		ok(t, err)
		t.Cleanup(func() { c.Close() })
		return &xmppClient{t: t, Conn: c}
	}
	c := dial()
	c.login("wrong")
	c.until("<failure .*<not-authorized/>")
	c = dial()
	c.send("<stream:stream to='localhost' xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams' version='1.0'><message to='p-%s@localhost'><body>no</body></message>", ben.me())
	c.until("<not-authorized")

	c = dial()
	c.login(pass)
	c.bind("desk")
	talk, garden := "p-"+ben.me().String()+"@localhost", "g-"+group+"@groups.localhost"
	c.send("<iq type='get' id='r'><query xmlns='jabber:iq:roster'/></iq>")
	if s := c.until("id='r'.*</iq>"); !strings.Contains(s, "<item jid='"+talk+"' name='Ben' subscription='both'/>") || strings.Contains(s, "Garden") {
		t.Error(s)
	}
	c.send("<iq type='get' id='p'><query xmlns='jabber:iq:private'><storage xmlns='storage:bookmarks'/></query></iq>")
	c.until("<conference jid='" + garden + "' name='Garden' autojoin='true'><nick>Anna</nick>")
	c.send("<iq type='get' id='q' to='localhost'><something xmlns='unknown'/></iq>")
	c.until("type='error' id='q'.*service-unavailable")

	// What came before, reading it, and an answer.
	c.send("<presence/>")
	s := c.until("<message .*</message>")
	if !strings.Contains(s, "<body>old &amp; gone</body>") || !strings.Contains(s, "<delay ") {
		t.Error(s)
	}
	old := anna.messages(ben.me())[0].Key
	c.send("<message to='%s' id='m1'><displayed xmlns='urn:xmpp:chat-markers:0' id='%s'/></message>", talk, old)
	until(t, "read", func() bool { n, _ := anna.talkState(ben.me()); return n == 0 })
	c.send("<message to='%s' type='chat' id='m2'><body>&gt; old\nnew &lt;3</body><reply xmlns='urn:xmpp:reply:0' id='%s'/><fallback xmlns='urn:xmpp:fallback:0' for='urn:xmpp:reply:0'><body start='0' end='6'/></fallback></message>", talk, old)
	until(t, "answered", func() bool {
		m := ben.messages(anna.me())
		return len(m) == 2 && m[1].Text == "new <3" && m[1].Answers == old
	})

	// A second program sees what the first one writes, and that one does not see it twice.
	d := dial()
	d.login(pass)
	d.bind("phone")
	d.send("<iq type='set' id='c'><enable xmlns='urn:xmpp:carbons:2'/></iq><presence/>")
	d.until("id='c'")
	c.send("<iq type='set' id='c'><enable xmlns='urn:xmpp:carbons:2'/></iq><message to='%s' type='chat' id='m3'><body>twice</body></message>", talk)
	d.until("<sent .*<body>twice</body>")
	ben.say(anna.me(), "quick")
	if s := c.until("<body>quick</body>.*?</message>"); strings.Contains(s, "twice") || strings.Contains(s, "roster") {
		t.Error("sent back: ", s)
	}
	// Deleting, by the name that the program gave it.
	c.send("<message to='%s' type='chat' id='m4'><retract xmlns='urn:xmpp:message-retract:1' id='m3'/></message>", talk)
	until(t, "deleted", func() bool { return len(ben.messages(anna.me())) == 3 })
	d.until("<retract [^>]*id='m3'/>")

	// The group.
	c.send("<presence to='%s/Nobody'><x xmlns='http://jabber.org/protocol/muc'/></presence>", garden)
	s = c.until("<subject>.*?</message>")
	if !strings.Contains(s, "/Anna' to='me@localhost/desk'><x xmlns='http://jabber.org/protocol/muc#user'>") || !strings.Contains(s, "<status code='110'/>") || !strings.Contains(s, "<body>Roses\n") {
		t.Error(s)
	}
	c.send("<message to='%s' type='groupchat' id='g1'><body>tulips</body></message>", garden)
	c.until("<message [^>]*type='groupchat' from='" + garden + "/Anna' [^>]*id='g1'><body>tulips</body>")
	until(t, "posted", func() bool { return strings.Contains(anna.reads(), "tulips") })

	// The history, a page at a time.
	c.send("<iq type='set' id='h'><query xmlns='urn:xmpp:mam:2' queryid='x'><x xmlns='jabber:x:data' type='submit'><field var='with'><value>%s</value></field></x><set xmlns='http://jabber.org/protocol/rsm'><max>2</max><before/></set></query></iq>", talk)
	s = c.until("id='h'.*</iq>")
	if strings.Count(s, "<result ") != 2 || !strings.Contains(s, "<body>quick</body>") || strings.Contains(s, "complete=") {
		t.Error(s)
	}
	c.send("<iq type='set' id='i'><query xmlns='urn:xmpp:mam:2'><x xmlns='jabber:x:data' type='submit'><field var='with'><value>%s</value></field></x><set xmlns='http://jabber.org/protocol/rsm'><after>%s</after></set></query></iq>", talk, old)
	if s = c.until("id='i'.*</iq>"); strings.Count(s, "<result ") != 2 || !strings.Contains(s, "complete='true'") || strings.Contains(s, "old") {
		t.Error(s)
	}

	// A file each way.
	data := noise(200_000)
	c.send("<iq type='get' id='u' to='upload.localhost'><request xmlns='urn:xmpp:http:upload:0' filename='x.bin' size='%d'/></iq>", len(data))
	put := regexp.MustCompile("<put url='([^']*)'").FindStringSubmatch(c.until("id='u'.*</iq>"))[1]
	r, err := http.NewRequest("PUT", put, bytes.NewReader(data))
	ok(t, err)
	a, err := http.DefaultClient.Do(r)
	ok(t, err)
	a.Body.Close()
	c.send("<message to='%s' type='chat' id='m5'><body>%s</body></message>", talk, put)
	until(t, "file", func() bool {
		m := ben.messages(anna.me())
		f := m[len(m)-1].Files
		return len(f) == 1 && f[0].Name == "x.bin" && bytes.Equal(ben.kept(f[0]), data)
	})
	u := regexp.MustCompile("<x xmlns='jabber:x:oob'><url>([^<]*)</url>").FindStringSubmatch(d.until("</url>"))[1]
	get := func(u string) (int, []byte) {
		a, err := http.Get(u)
		ok(t, err)
		defer a.Body.Close()
		b, err := io.ReadAll(a.Body)
		ok(t, err)
		return a.StatusCode, b
	}
	if n, b := get(u); n != 200 || !bytes.Equal(b, data) {
		t.Error("the file is another one", n)
	}
	if n, _ := get(strings.Replace(u, "/file/", "/file/0", 1)); n != 404 {
		t.Error("a file without its address", n)
	}
	c.send("</stream:stream>")
	c.until("</stream:stream>")
	ok(t, anna.SetFeature("xmpp", false)) // it ends the other one
	if _, err := io.ReadAll(d); err != nil {
		t.Error(err)
	}
}
