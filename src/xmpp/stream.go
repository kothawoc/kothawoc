// Package xmpp lets XMPP (Jabber) programs on this device read and write in
// conversations and groups. Friends are contacts, and groups are rooms (XEP-0045). It
// has one user, and talks to no other server.
package xmpp

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"kothawoc/chat"
)

const (
	// Domain is where programs look for a server without being told.
	Domain  = "localhost"
	groups  = "groups." + Domain
	uploads = "upload." + Domain

	mostStanza  = 1 << 20
	mostBefore  = 64 << 10 // before logging in
	loginTime   = time.Minute
	writeTime   = 30 * time.Second
	mostClients = 50
)

// Server answers programs.
type Server struct {
	Stream *chat.Stream
	Log    *slog.Logger
	TLS    *tls.Config // nil for no encryption

	pass  string
	addr  string
	used  func()
	files files

	saying sync.RWMutex // held until the ID of what is said is known
	mu     sync.Mutex
	sent   map[string]string // the program's ID of a message, by ours
	origin map[string]string // the same for the one that it gets back (XEP-0359)
	given  map[string]bool   // messages that a program got as news, by room and key
}

// Serve answers until done is closed.
func (s *Server) Serve(ln net.Listener, pass string, done <-chan struct{}) error {
	s.pass, s.addr = pass, ln.Addr().String()
	s.sent, s.origin, s.given = map[string]string{}, map[string]string{}, map[string]bool{}
	s.files.slots = map[string]slot{}
	var wg sync.WaitGroup
	defer wg.Wait()
	s.used = sync.OnceFunc(func() {
		s.Stream.Refresh()
		wg.Go(func() { s.Stream.Run(done) })
	})
	web := &passed{conns: make(chan net.Conn), done: done, addr: ln.Addr()}
	wg.Go(func() {
		srv := &http.Server{Handler: http.HandlerFunc(s.serveFile), ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(s.Log.Handler(), slog.LevelDebug)}
		defer srv.Close()
		srv.Serve(web)
	})
	wg.Go(func() { <-done; ln.Close() })
	places := make(chan struct{}, mostClients)
	for {
		c, err := ln.Accept()
		if err != nil {
			select {
			case <-done:
				return nil
			default:
			}
			if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
				continue
			}
			return err
		}
		select {
		case places <- struct{}{}:
		default:
			c.Close()
			continue
		}
		wg.Go(func() {
			defer func() { <-places }()
			s.accept(c, web, done)
		})
	}
}

// accept finds out what the program speaks: files go through HTTP on the same port.
func (s *Server) accept(c net.Conn, web *passed, done <-chan struct{}) {
	c.SetDeadline(time.Now().Add(loginTime))
	r := bufio.NewReader(c)
	if b, err := r.Peek(1); err != nil || b[0] >= 'A' && b[0] <= 'Z' {
		if err != nil {
			c.Close()
			return
		}
		c.SetDeadline(time.Time{})
		select {
		case web.conns <- peeked{c, r}:
		case <-done:
			c.Close()
		}
		return
	}
	x := &session{s: s, conn: c, r: r, rooms: map[string]int{}, told: map[string]string{}, there: map[string]map[string]occupant{}, done: make(chan struct{})}
	defer func() { x.conn.Close() }()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-done:
			c.SetDeadline(time.Now().Add(2 * time.Second))
			x.write("<stream:error><system-shutdown xmlns='urn:ietf:params:xml:ns:xmpp-streams'/></stream:error></stream:stream>")
			c.Close()
		case <-stop:
		}
	}()
	if err := x.run(); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
		s.Log.Debug("a chat program left", "err", err)
	}
}

type peeked struct {
	net.Conn
	r *bufio.Reader
}

func (p peeked) Read(b []byte) (int, error) { return p.r.Read(b) }

// passed is a listener for connections that came through another one.
type passed struct {
	conns chan net.Conn
	done  <-chan struct{}
	addr  net.Addr
}

func (p *passed) Accept() (net.Conn, error) {
	select {
	case c := <-p.conns:
		return c, nil
	case <-p.done:
		return nil, net.ErrClosed
	}
}

func (p *passed) Close() error   { return nil }
func (p *passed) Addr() net.Addr { return p.addr }

// node is any element.
type node struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Text    string     `xml:",chardata"`
	Nodes   []node     `xml:",any"`
}

func (n *node) attr(name string) string {
	for _, a := range n.Attrs {
		if a.Name.Local == name && a.Name.Space == "" {
			return a.Value
		}
	}
	return ""
}

// child finds the first element with this name inside; space "" is any.
func (n *node) child(space, name string) *node {
	if n == nil {
		return nil
	}
	for i := range n.Nodes {
		if c := &n.Nodes[i]; c.XMLName.Local == name && (space == "" || c.XMLName.Space == space) {
			return c
		}
	}
	return nil
}

func (n *node) text(name string) string {
	if c := n.child("", name); c != nil {
		return strings.TrimSpace(c.Text)
	}
	return ""
}

// esc is a text inside of XML.
func esc(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return plainLines.Replace(b.String())
}

// Some programs do not understand these numbers.
var plainLines = strings.NewReplacer("&#xA;", "\n", "&#x9;", "\t")

// session is one program.
type session struct {
	s    *Server
	conn net.Conn
	r    *bufio.Reader
	dec  *xml.Decoder
	left *io.LimitedReader

	resource string
	done     chan struct{}

	mu      sync.Mutex                     // for writing, and for these
	rooms   map[string]int                 // groups that it is in, and up to where it was told all on entering
	told    map[string]string              // what a room is about or what a contact is like, to tell only changes
	there   map[string]map[string]occupant // who is in a room, by ID, as the program knows it
	carbons bool
	ready   bool // it wants messages
	pos     int
}

func (x *session) me() string   { return chat.User + "@" + Domain }
func (x *session) full() string { return x.me() + "/" + x.resource }

func (x *session) write(s string) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.writeNow(s)
}

func (x *session) writeNow(s string) error {
	x.conn.SetWriteDeadline(time.Now().Add(writeTime))
	_, err := io.WriteString(x.conn, s)
	return err
}

// byteReader keeps the decoder from reading ahead, as what follows may be encrypted.
type byteReader struct {
	r *bufio.Reader
	l *io.LimitedReader
}

func (b byteReader) Read(p []byte) (int, error) { return b.l.Read(p) }
func (b byteReader) ReadByte() (byte, error) {
	if b.l.N <= 0 {
		return 0, errors.New("too long")
	}
	b.l.N--
	return b.r.ReadByte()
}

// open begins a stream, as is done again after each step of logging in.
func (x *session) open(features string) error {
	x.left = &io.LimitedReader{R: x.r, N: mostBefore}
	x.dec = xml.NewDecoder(byteReader{x.r, x.left})
	for {
		t, err := x.dec.Token()
		if err != nil {
			return err
		}
		if e, ok := t.(xml.StartElement); ok {
			if e.Name.Local != "stream" || e.Name.Space != "http://etherx.jabber.org/streams" {
				return errors.New("that is not XMPP")
			}
			break
		}
	}
	return x.write(fmt.Sprintf("<?xml version='1.0'?><stream:stream xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams' id='%s' from='%s' version='1.0'><stream:features>%s</stream:features>", rand.Text(), Domain, features))
}

func (x *session) next(most int64) (*node, error) {
	x.left.N = most
	for {
		t, err := x.dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := t.(type) {
		case xml.StartElement:
			n := &node{}
			return n, x.dec.DecodeElement(n, &t)
		case xml.EndElement:
			return nil, io.EOF
		case xml.CharData: // some send spaces to keep the connection
			x.left.N = most
		}
	}
}

const saslNS = "urn:ietf:params:xml:ns:xmpp-sasl"

func (x *session) run() error {
	secure := false
	for in := false; !in; {
		f := "<mechanisms xmlns='" + saslNS + "'><mechanism>PLAIN</mechanism></mechanisms>"
		if x.s.TLS != nil && !secure {
			f = "<starttls xmlns='urn:ietf:params:xml:ns:xmpp-tls'/>" + f
		}
		if err := x.open(f); err != nil {
			return err
		}
		for again := false; !again; {
			n, err := x.next(mostBefore)
			if err != nil {
				return err
			}
			switch {
			case n.XMLName.Local == "starttls" && x.s.TLS != nil && !secure:
				if err := x.write("<proceed xmlns='urn:ietf:params:xml:ns:xmpp-tls'/>"); err != nil {
					return err
				}
				if x.r.Buffered() > 0 {
					return errors.New("something came too early") // it would be taken for encrypted
				}
				c := tls.Server(x.conn, x.s.TLS)
				if err := c.Handshake(); err != nil {
					return err
				}
				x.mu.Lock()
				x.conn, x.r = c, bufio.NewReader(c)
				x.mu.Unlock()
				secure, again = true, true
			case n.XMLName.Local == "auth":
				if err := x.login(n); err != nil {
					x.write("<failure xmlns='" + saslNS + "'><not-authorized/><text>" + esc(err.Error()) + "</text></failure></stream:stream>")
					return err
				}
				if err := x.write("<success xmlns='" + saslNS + "'/>"); err != nil {
					return err
				}
				in, again = true, true
			default:
				x.write("<stream:error><not-authorized xmlns='urn:ietf:params:xml:ns:xmpp-streams'/></stream:error></stream:stream>")
				return errors.New("it did not log in")
			}
		}
	}
	x.conn.SetDeadline(time.Time{})
	x.s.used()
	if err := x.open("<bind xmlns='urn:ietf:params:xml:ns:xmpp-bind'/><session xmlns='urn:ietf:params:xml:ns:xmpp-session'><optional/></session>"); err != nil {
		return err
	}
	var wg sync.WaitGroup
	defer func() {
		close(x.done)
		x.conn.Close()
		wg.Wait()
	}()
	for {
		n, err := x.next(mostStanza)
		if err != nil {
			if errors.Is(err, io.EOF) {
				x.write("</stream:stream>")
			}
			return err
		}
		was := x.resource
		if err := x.stanza(n); err != nil {
			return err
		}
		if was == "" && x.resource != "" {
			x.pos = x.s.position()
			wg.Go(x.follow)
		}
	}
}

func (x *session) login(n *node) error {
	wrong := errors.New("the user is \"" + chat.User + "@" + Domain + "\", with the password that Kothawoc shows in its settings")
	if n.attr("mechanism") != "PLAIN" {
		return errors.New("only PLAIN is possible")
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(n.Text))
	if err != nil {
		return err
	}
	l := bytes.Split(b, []byte{0})
	if len(l) != 3 || subtle.ConstantTimeCompare(l[2], []byte(x.s.pass)) != 1 || string(l[1]) != chat.User {
		time.Sleep(time.Second)
		return wrong
	}
	if _, ok := x.s.Stream.House.Me(); !ok {
		return errors.New("make your card in Kothawoc first, under People")
	}
	return nil
}

func (s *Server) position() (pos int) {
	s.Stream.Look(func(_ []*chat.Log, now int) { pos = now })
	return pos
}
