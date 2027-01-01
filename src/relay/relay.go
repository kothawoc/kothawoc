package relay

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"sync"
	"time"

	"kothawoc/identity"
	"kothawoc/link"
	"kothawoc/tunnel"
)

// Name is the service between two devices. The request has the ID of the Syncthing
// that is wanted, and that of the one that asks. The answer is one byte: whether it
// is there. If the device that asked sends one too, the connection is made. Others
// may have it as well, and then only one gets that. What follows is as in a tunnel.
const Name = "syncthing@kothawoc.v1"

const (
	protocol    = "bep-relay"
	pingEvery   = time.Minute
	silentFor   = 5 * time.Minute / 2
	helloFor    = 20 * time.Second
	sessionFor  = time.Minute
	askFor      = 20 * time.Second // Tor can be slow
	maxConns    = 400
	maxSessions = 100
)

// Server is the relay for the programs on this device.
type Server struct {
	Node *link.Node
	Log  *slog.Logger

	mu       sync.Mutex
	on       context.Context // while Serve runs
	port     int
	joined   map[ID]*member
	sessions map[string]chan *net.TCPConn
}

// member is a Syncthing that waits for others to connect.
type member struct {
	mu   sync.Mutex
	conn net.Conn
}

func (m *member) send(f func(io.Writer) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.conn.SetWriteDeadline(time.Now().Add(helloFor))
	return f(m.conn)
}

// short is the start of an ID as Syncthing shows it.
func short(id ID) string { return base32.StdEncoding.EncodeToString(id[:])[:7] }

// Serve answers programs until ctx ends.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	cert, err := certificate()
	if err != nil {
		return err
	}
	conf := &tls.Config{
		Certificates: []tls.Certificate{cert}, NextProtos: []string{protocol}, MinVersion: tls.VersionTLS12,
		ClientAuth: tls.RequireAnyClientCert, SessionTicketsDisabled: true,
	}
	s.mu.Lock()
	s.on, s.port = ctx, ln.Addr().(*net.TCPAddr).Port
	s.joined, s.sessions = map[ID]*member{}, map[string]chan *net.TCPConn{}
	s.mu.Unlock()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer context.AfterFunc(ctx, func() { ln.Close() })()
	free := make(chan struct{}, maxConns)
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case free <- struct{}{}:
		default:
			c.Close()
			continue
		}
		wg.Go(func() {
			defer func() { <-free }()
			s.serve(ctx, c.(*net.TCPConn), conf)
		})
	}
}

// certificate makes one for this start. Programs need not know it, as they are on
// this device.
func certificate() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	t := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().AddDate(20, 0, 0)}
	der, err := x509.CreateCertificate(rand.Reader, t, t, key.Public(), key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, err
}

// begun is a connection of which the first byte was read already.
type begun struct {
	net.Conn
	first []byte
}

func (b *begun) Read(p []byte) (int, error) {
	if len(b.first) > 0 && len(p) > 0 {
		n := copy(p, b.first)
		b.first = b.first[n:]
		return n, nil
	}
	return b.Conn.Read(p)
}

func (s *Server) serve(ctx context.Context, c *net.TCPConn, conf *tls.Config) {
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	c.SetDeadline(time.Now().Add(helloFor))
	first := make([]byte, 1)
	if _, err := io.ReadFull(c, first); err != nil {
		c.Close()
		return
	}
	b := &begun{c, first}
	if first[0] != 0x16 { // not TLS
		s.session(b, c)
		return
	}
	defer c.Close()
	t := tls.Server(b, conf)
	if err := t.HandshakeContext(ctx); err != nil {
		s.Log.Info("a program could not connect to the relay", "err", err)
		return
	}
	id := ID(sha256.Sum256(t.ConnectionState().PeerCertificates[0].Raw))
	kind, body, err := read(t)
	if err != nil {
		return
	}
	switch kind {
	case joinRelay:
		s.member(ctx, id, t)
	case connect:
		to, err := takeID(body)
		if err != nil {
			respond(t, unexpected)
			return
		}
		s.connect(ctx, id, to, t)
	default:
		respond(t, unexpected)
	}
}

// member stays until the program goes.
func (s *Server) member(ctx context.Context, id ID, t net.Conn) {
	m := &member{conn: t}
	s.mu.Lock()
	taken := s.joined[id] != nil
	if !taken {
		s.joined[id] = m
	}
	s.mu.Unlock()
	if taken {
		respond(t, already)
		return
	}
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.joined, id)
	}()
	if m.send(func(w io.Writer) error { return respond(w, success) }) != nil {
		return
	}
	s.Log.Info("Syncthing can be reached by other devices", "id", short(id))
	defer s.Log.Info("Syncthing left", "id", short(id))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		tick := time.NewTicker(pingEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				m.send(func(w io.Writer) error { return write(w, ping, nil) })
			}
		}
	}()
	for {
		t.SetReadDeadline(time.Now().Add(silentFor))
		kind, _, err := read(t)
		if err != nil {
			return
		}
		switch kind {
		case ping:
			if m.send(func(w io.Writer) error { return write(w, pong, nil) }) != nil {
				return
			}
		case pong:
		default:
			m.send(func(w io.Writer) error { return respond(w, unexpected) })
			return
		}
	}
}

// expect prepares for a connection with a new key.
func (s *Server) expect() (key string, conn chan *net.TCPConn, done func(), ok bool) {
	b := make([]byte, 32)
	rand.Read(b)
	key, conn = string(b), make(chan *net.TCPConn, 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sessions) >= maxSessions {
		return "", nil, nil, false
	}
	s.sessions[key] = conn
	return key, conn, func() {
		s.mu.Lock()
		delete(s.sessions, key)
		s.mu.Unlock()
		select {
		case c := <-conn: // too late
			c.Close()
		default:
		}
	}, true
}

// session hands a connection to who expects it.
func (s *Server) session(r io.Reader, c *net.TCPConn) {
	kind, body, err := read(r)
	var key []byte
	if err == nil && kind == joinSession {
		key, _, err = take(body, 32)
	} else if err == nil {
		err = errMessage
	}
	if err != nil {
		c.Close()
		return
	}
	s.mu.Lock()
	conn := s.sessions[string(key)]
	delete(s.sessions, string(key))
	if conn != nil && respond(c, success) == nil {
		c.SetDeadline(time.Time{})
		conn <- c // has room, and only one can have the key
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	if conn == nil {
		respond(c, notFound)
	}
	c.Close()
}

// carry waits for a program to connect, and then joins it with another device.
func (s *Server) carry(ctx context.Context, conn chan *net.TCPConn, ch link.Channel) {
	select {
	case c := <-conn:
		tunnel.Join(ctx, c, ch, ch)
	case <-time.After(sessionFor):
	case <-ctx.Done():
	}
}

// connect looks for the device with the Syncthing that another one here wants.
func (s *Server) connect(ctx context.Context, from, to ID, t net.Conn) {
	ch := s.ask(append(to[:], from[:]...))
	if ch == nil {
		respond(t, notFound)
		return
	}
	defer ch.Close()
	key, conn, done, ok := s.expect()
	if !ok {
		write(t, full, nil)
		return
	}
	defer done()
	t.SetDeadline(time.Now().Add(helloFor)) // asking took some time
	if _, err := ch.Write([]byte{1}); err != nil {
		respond(t, notFound)
		return
	}
	if invite(t, to, []byte(key), s.port, false) != nil {
		return
	}
	t.Close() // this one is done, and the next takes its place
	s.Log.Info("Syncthing connects to one on another device", "from", short(from), "to", short(to))
	s.carry(ctx, conn, ch)
}

// ask asks all devices that are linked, and returns a channel to one that has it.
func (s *Server) ask(ids []byte) link.Channel {
	peers := map[identity.ID]bool{}
	for _, l := range s.Node.Links() {
		peers[l.Peer] = true
	}
	found, over := make(chan link.Channel), make(chan struct{})
	defer close(over)
	var wg sync.WaitGroup
	for p := range peers {
		wg.Go(func() {
			ch, err := s.Node.Open(p, Name, ids)
			if err != nil {
				return // such as an older version
			}
			late := time.AfterFunc(askFor, func() { ch.Close() })
			b := make([]byte, 1)
			if _, err := io.ReadFull(ch, b); err != nil || b[0] != 1 || !late.Stop() {
				ch.Close()
				return
			}
			select {
			case found <- ch:
			case <-over:
				ch.Close()
			}
		})
	}
	none := make(chan struct{})
	go func() { wg.Wait(); close(none) }()
	select {
	case ch := <-found:
		return ch
	case <-none:
	case <-time.After(askFor):
	}
	return nil
}

// Handle answers another device of the user.
func (s *Server) Handle(l *link.Link, ch link.Channel, extra []byte) {
	var to, from ID
	if len(extra) != len(to)+len(from) {
		return
	}
	copy(from[:], extra[copy(to[:], extra):])
	s.mu.Lock()
	ctx, m := s.on, s.joined[to]
	s.mu.Unlock()
	if m == nil || ctx.Err() != nil {
		ch.Write([]byte{0})
		return
	}
	if _, err := ch.Write([]byte{1}); err != nil {
		return
	}
	late := time.AfterFunc(sessionFor, func() { ch.Close() })
	if _, err := io.ReadFull(ch, make([]byte, 1)); err != nil || !late.Stop() {
		return // another one was faster
	}
	key, conn, done, ok := s.expect()
	if !ok {
		return
	}
	defer done()
	if err := m.send(func(w io.Writer) error { return invite(w, from, []byte(key), s.port, true) }); err != nil {
		if !errors.Is(err, net.ErrClosed) {
			s.Log.Info("Syncthing did not take a connection", "id", short(to), "err", err)
		}
		return
	}
	s.Log.Info("Syncthing gets a connection from another device", "from", short(from), "to", short(to), "device", l.Peer.Fingerprint())
	s.carry(ctx, conn, ch)
}
