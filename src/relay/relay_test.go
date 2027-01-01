package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"kothawoc/identity"
	"kothawoc/link"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// device has a relay, and a link to others.
type device struct {
	*Server
	id   identity.ID
	addr string
	stop func()
}

func newDevice(t *testing.T) *device {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	ok(t, err)
	signer, err := ssh.NewSignerFromKey(key)
	ok(t, err)
	id, err := identity.FromSSH(signer.PublicKey())
	ok(t, err)
	d := &device{id: id, Server: &Server{Log: slog.New(slog.DiscardHandler)}}
	d.Node = &link.Node{Signer: signer, Trusted: func(identity.ID) bool { return true }, Services: map[string]link.Handler{Name: d.Handle}}
	t.Cleanup(d.Node.Close)
	d.start(t)
	return d
}

func (d *device) start(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- d.Serve(ctx, ln) }()
	d.addr = ln.Addr().String()
	d.stop = func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
			done <- nil
		case <-time.After(5 * time.Second):
			t.Error("the relay does not stop")
		}
	}
	t.Cleanup(d.stop)
}

type direct struct{ addr string }

func (direct) Name() string { return "tcp" }
func (d direct) Dial(ctx context.Context, _ identity.ID) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "tcp", d.addr)
}
func (direct) Listen(context.Context) (net.Listener, error) { return nil, errors.ErrUnsupported }

func connectDevices(t *testing.T, a, b *device) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	go b.Node.Serve(t.Context(), "tcp", ln)
	_, err = a.Node.Connect(t.Context(), direct{ln.Addr().String()}, b.id)
	ok(t, err)
	for range 500 {
		if len(b.Node.Links()) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("not linked")
}

// program is as Syncthing is to a relay.
type program struct {
	t    *testing.T
	cert tls.Certificate
	id   ID
}

func newProgram(t *testing.T) *program {
	c, err := certificate()
	ok(t, err)
	return &program{t, c, sha256.Sum256(c.Certificate[0])}
}

func (p *program) dial(addr string) net.Conn {
	p.t.Helper()
	c, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{p.cert}, NextProtos: []string{protocol}})
	ok(p.t, err)
	p.t.Cleanup(func() { c.Close() })
	if got := c.ConnectionState().NegotiatedProtocol; got != protocol {
		p.t.Fatalf("protocol %q", got)
	}
	c.SetDeadline(time.Now().Add(20 * time.Second))
	return c
}

func want(t *testing.T, c io.Reader, kind uint32, code uint32) []byte {
	t.Helper()
	k, body, err := read(c)
	ok(t, err)
	if k != kind || kind == response && binary.BigEndian.Uint32(body) != code {
		t.Fatalf("got message %d %x, want %d with %d", k, body, kind, code)
	}
	return body
}

func (p *program) join(addr string) net.Conn {
	p.t.Helper()
	c := p.dial(addr)
	ok(p.t, write(c, joinRelay, nil))
	want(p.t, c, response, success)
	return c
}

// accept follows an invitation.
func accept(t *testing.T, c net.Conn, from ID, server bool) *net.TCPConn {
	t.Helper()
	body := want(t, c, invitation, 0)
	who, err := takeID(body)
	ok(t, err)
	_, rest, _ := take(body, 32)
	key, rest, err := take(rest, 32)
	ok(t, err)
	_, rest, err = take(rest, 32)
	ok(t, err)
	if who != from || len(rest) != 8 || (rest[7] == 1) != server {
		t.Fatalf("from %x, rest %x", who, rest)
	}
	s, err := net.DialTCP("tcp", nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(binary.BigEndian.Uint32(rest))})
	ok(t, err)
	t.Cleanup(func() { s.Close() })
	s.SetDeadline(time.Now().Add(20 * time.Second))
	ok(t, write(s, joinSession, opaque(nil, key)))
	want(t, s, response, success)
	// It is good for one.
	again, err := net.Dial("tcp", s.RemoteAddr().String())
	ok(t, err)
	defer again.Close()
	ok(t, write(again, joinSession, opaque(nil, key)))
	want(t, again, response, notFound)
	return s
}

func TestRelay(t *testing.T) {
	a, b, c := newDevice(t), newDevice(t), newDevice(t)
	connectDevices(t, a, b)
	connectDevices(t, a, c)
	here, there := newProgram(t), newProgram(t)
	waiting := there.join(b.addr)
	same := there.dial(b.addr)
	ok(t, write(same, joinRelay, nil))
	want(t, same, response, already)
	ok(t, write(waiting, ping, nil))
	want(t, waiting, pong, 0)

	ask := func(who ID) net.Conn {
		r := here.dial(a.addr)
		ok(t, write(r, connect, opaque(nil, who[:])))
		return r
	}
	want(t, ask(ID{1}), response, notFound)
	for range 3 { // at c there is none, which does not matter
		mine := accept(t, ask(there.id), there.id, false)
		// It may speak before the other one has come.
		_, err := mine.Write([]byte("early"))
		ok(t, err)
		theirs := accept(t, waiting, here.id, true)
		big := make([]byte, 3<<20)
		rand.Read(big)
		go func() { mine.Write(big); mine.CloseWrite() }()
		got, err := io.ReadAll(theirs)
		ok(t, err)
		if !bytes.Equal(got, append([]byte("early"), big...)) {
			t.Fatalf("got %d bytes", len(got))
		}
		_, err = theirs.Write([]byte("back")) // also once the other direction has ended
		ok(t, err)
		theirs.CloseWrite()
		if got, err := io.ReadAll(mine); err != nil || string(got) != "back" {
			t.Fatalf("%q %v", got, err)
		}
	}
	for _, d := range []*device{a, b} {
		n := -1
		for range 200 {
			d.mu.Lock()
			n = len(d.sessions)
			d.mu.Unlock()
			if n == 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if n != 0 {
			t.Errorf("%d sessions stay", n)
		}
	}

	// Gone, and back.
	waiting.Close()
	until := time.Now().Add(5 * time.Second)
	for {
		if k, _, err := read(ask(there.id)); err == nil && k == response {
			break
		}
		if time.Now().After(until) {
			t.Fatal("it is still found")
		}
	}
	waiting = there.join(b.addr)
	mine := accept(t, ask(there.id), there.id, false)
	accept(t, waiting, here.id, true)
	b.stop() // ends what is open, without looking like a normal end
	if _, err := io.ReadAll(mine); err == nil {
		t.Error("cut off, but it looks complete")
	}
	want(t, ask(there.id), response, notFound)
}

// Nonsense must not hurt.
func TestNonsense(t *testing.T) {
	d := newDevice(t)
	p := newProgram(t)
	for _, b := range [][]byte{{0}, []byte("GET / HTTP/1.0\r\n\r\n"), {0x16, 3, 1, 255, 255}, bytes.Repeat([]byte{0x9E, 0x79, 0xBC, 0x40}, 400)} {
		c, err := net.Dial("tcp", d.addr)
		ok(t, err)
		c.Write(b)
		c.(*net.TCPConn).CloseWrite()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		io.Copy(io.Discard, c)
		c.Close()
	}
	for _, body := range [][]byte{nil, {0, 0, 0, 32}, {255, 255, 255, 255, 1}, opaque(nil, []byte("short"))} {
		c := p.dial(d.addr)
		ok(t, write(c, connect, body))
		want(t, c, response, unexpected)
	}
	c := p.join(d.addr)
	ok(t, write(c, joinSession, nil))
	want(t, c, response, unexpected)
	p.join(newDevice(t).addr)
}
