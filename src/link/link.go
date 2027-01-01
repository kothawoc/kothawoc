// Package link connects two devices over SSH. Once a link is up neither side
// is the server: both use the same methods to open channels, and both decide
// which services they answer.
package link

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/gliderlabs/ssh"
	gossh "golang.org/x/crypto/ssh"

	"personalsync/identity"
)

// Transport moves bytes. It proves nothing about who is at the other end; the
// SSH layer above it does that.
type Transport interface {
	Name() string // "tcp", "tor"
	// Dial connects to a device. It can take minutes over Tor and must stop
	// when ctx ends.
	Dial(ctx context.Context, peer identity.ID) (net.Conn, error)
	Listen(ctx context.Context) (net.Listener, error)
}

// Channel is a two-way stream for one use of one service.
type Channel = gossh.Channel

// Handler serves one channel opened by the other device. The channel is closed
// when it returns. extra is whatever the opener sent with the request.
type Handler func(l *Link, ch Channel, extra []byte)

var (
	// ErrRefused means the other device does not offer the service. The link
	// is still usable.
	ErrRefused = errors.New("refused by the other device")
	// ErrDuplicate means the devices are already linked over this transport.
	ErrDuplicate = errors.New("already linked")
	// ErrNotLinked means there is no link to the device at the moment.
	ErrNotLinked = errors.New("not linked to this device")
	errClosed    = errors.New("closed")
)

const (
	helloRequest     = "hello@personalsync.v1"
	keepaliveRequest = "keepalive@personalsync.v1"
	// Tor links often take 30 seconds or more, so be patient.
	handshakeTimeout = 2 * time.Minute
	// GuestService is all that a device that is not trusted may open.
	GuestService = "pair@personalsync.v1"
	guestTimeout = 10 * time.Minute
)

// Node is this device's end of all its links. Set the fields before use.
type Node struct {
	Signer gossh.Signer
	// Trusted says which are the user's own devices. They may connect, in either
	// direction, and use Services.
	Trusted func(identity.ID) bool
	// Services maps a name such as "ping@v1" to its handler. Anything else is
	// refused.
	Services map[string]Handler
	// Friend says which devices belong to other people whom the user trusts. They
	// may connect as well, but use nothing except FriendServices. nil means none.
	Friend         func(identity.ID) bool
	FriendServices map[string]Handler
	// Vouched, if set, is asked about a device that wants to connect and is not
	// known. claim is what it says about itself; see Claim. If it returns true,
	// Trusted or Friend must know the device from then on.
	Vouched func(id identity.ID, claim string) bool
	// Claim, if set, is what this device says about itself when it connects to
	// that of a friend.
	Claim func(to identity.ID) string
	// OnLink, if set, is called in its own goroutine for each new link to an own
	// device, and OnFriend for one to that of a friend.
	OnLink   func(*Link)
	OnFriend func(*Link)
	Log      *slog.Logger
	// Keepalive is how often to check that the other device is there. A link
	// that misses one for twice as long is closed. Default 30 seconds.
	Keepalive time.Duration

	mu     sync.Mutex
	links  map[linkKey]*Link
	guest  Guest
	closed bool // see Close
}

// Guest serves a device that is not trusted. It has proved its key.
type Guest func(peer identity.ID, ch Channel)

type linkKey struct {
	peer identity.ID
	via  string
}

// Link is a live connection to a trusted device.
type Link struct {
	Peer identity.ID
	// Friend means that it is not one of the user's own.
	Friend bool
	// Claim is what the other device said about itself, if it connected.
	Claim string
	Via   string // transport name
	// Outgoing records who dialled. It only matters for removing duplicates.
	Outgoing bool

	conn gossh.Conn
	done chan struct{}
}

// Open asks the other device for a service.
func (l *Link) Open(service string, extra []byte) (Channel, error) {
	ch, reqs, err := l.conn.OpenChannel(service, extra)
	if err != nil {
		var refused *gossh.OpenChannelError
		if errors.As(err, &refused) {
			return nil, fmt.Errorf("%s: %w: %s", service, ErrRefused, refused.Message)
		}
		return nil, fmt.Errorf("%s: %w", service, err)
	}
	go gossh.DiscardRequests(reqs)
	return ch, nil
}

func (l *Link) Close() error { return l.conn.Close() }

// Done is closed when the link has ended.
func (l *Link) Done() <-chan struct{} { return l.done }

func (n *Node) id() (identity.ID, error) { return identity.FromSSH(n.Signer.PublicKey()) }

func (n *Node) log() *slog.Logger {
	if n.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return n.Log
}

// Links returns the current links to the user's own devices.
func (n *Node) Links() []*Link { return n.pick(func(l *Link) bool { return !l.Friend }) }

// Friends returns the current links to devices of other people.
func (n *Node) Friends() []*Link { return n.pick(func(l *Link) bool { return l.Friend }) }

func (n *Node) pick(want func(*Link) bool) []*Link {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]*Link, 0, len(n.links))
	for _, l := range n.links {
		if want(l) {
			out = append(out, l)
		}
	}
	return out
}

func every(*Link) bool { return true }

func (n *Node) friend(id identity.ID) bool {
	return !n.Trusted(id) && n.Friend != nil && n.Friend(id)
}

func (n *Node) known(id identity.ID) bool { return n.Trusted(id) || n.friend(id) }

// Holds reports whether the link is still allowed to be what it is.
func (n *Node) Holds(l *Link) bool {
	if l.Friend {
		return n.friend(l.Peer)
	}
	return n.Trusted(l.Peer)
}

// replaceTime is how long Open waits for a link that replaces one that has just
// ended. That happens when both devices dial at once.
const replaceTime = 3 * time.Second

// Open asks a device for a service over the best link to it. Tor is the
// slowest, so it is used only when nothing else works.
func (n *Node) Open(peer identity.ID, service string, extra []byte) (Channel, error) {
	err := ErrNotLinked
	var ended []*Link
	for until := time.Now().Add(replaceTime); ; time.Sleep(50 * time.Millisecond) {
		for _, l := range n.byPreference(peer) {
			if slices.Contains(ended, l) {
				continue
			}
			var ch Channel
			ch, err = l.Open(service, extra)
			if err == nil || errors.Is(err, ErrRefused) {
				return ch, err
			}
			ended = append(ended, l)
		}
		if len(ended) == 0 || time.Now().After(until) || n.isClosed() {
			return nil, err
		}
	}
}

func (n *Node) isClosed() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.closed
}

// Best returns the link Open would try first, or nil.
func (n *Node) Best(peer identity.ID) *Link {
	if ls := n.byPreference(peer); len(ls) > 0 {
		return ls[0]
	}
	return nil
}

func (n *Node) byPreference(peer identity.ID) []*Link {
	var direct, viaTor []*Link
	for _, l := range n.pick(every) {
		switch {
		case l.Peer != peer:
		case l.Via == "tor":
			viaTor = append(viaTor, l)
		default:
			direct = append(direct, l)
		}
	}
	return append(direct, viaTor...)
}

// Linked reports whether there is a link to peer over the named transport.
func (n *Node) Linked(peer identity.ID, via string) bool { return n.Link(peer, via) != nil }

// Link returns the one to peer over the named transport, or nil.
func (n *Node) Link(peer identity.ID, via string) *Link {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.links[linkKey{peer, via}]
}

// Close ends all links, also those that are just being made.
func (n *Node) Close() {
	n.mu.Lock()
	n.closed = true
	n.mu.Unlock()
	for _, l := range n.pick(every) {
		l.Close()
	}
}

// add registers a link, or returns ErrDuplicate if an existing one is better.
func (n *Node) add(l *Link) error {
	self, err := n.id()
	if err != nil {
		return err
	}
	key := linkKey{l.Peer, l.Via}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		l.Close()
		return errClosed
	}
	if old := n.links[key]; old != nil {
		// If both devices dialled at once, both keep the link dialled by the
		// device with the lower ID, so they agree without asking. If the same
		// device dialled again, its old link must be dead: use the new one.
		selfLower := string(self[:]) < string(l.Peer[:])
		if old.Outgoing != l.Outgoing && old.Outgoing == selfLower {
			n.mu.Unlock()
			return ErrDuplicate
		}
		defer old.Close()
	}
	if n.links == nil {
		n.links = map[linkKey]*Link{}
	}
	n.links[key] = l
	n.mu.Unlock()

	go n.watch(key, l)
	if on := n.OnLink; on != nil && !l.Friend {
		go on(l)
	}
	if on := n.OnFriend; on != nil && l.Friend {
		go on(l)
	}
	return nil
}

// Check closes the links where no answer comes in time.
func (n *Node) Check(within time.Duration) {
	for _, l := range n.pick(every) {
		go n.ping(l, within)
	}
}

func (n *Node) ping(l *Link, within time.Duration) {
	timer := time.AfterFunc(within, func() {
		n.log().Warn("no reply, closing link", "peer", l.Peer.Fingerprint(), "via", l.Via)
		l.Close()
	})
	l.conn.SendRequest(keepaliveRequest, true, nil)
	timer.Stop()
}

// watch checks the link is alive and forgets it when it ends.
func (n *Node) watch(key linkKey, l *Link) {
	log := n.log().With("peer", l.Peer.Fingerprint(), "via", l.Via)
	log.Info("link up", "outgoing", l.Outgoing)
	go func() {
		l.conn.Wait()
		// First, so that who waits for Done does not find it among the links.
		n.mu.Lock()
		if n.links[key] == l {
			delete(n.links, key)
		}
		n.mu.Unlock()
		close(l.done)
	}()
	every := n.Keepalive
	if every <= 0 {
		every = 30 * time.Second
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for alive := true; alive; {
		select {
		case <-l.done:
			alive = false
		case <-tick.C:
			n.ping(l, 2*every)
		}
	}
	log.Info("link down")
}

// serve answers one request for a service.
func (n *Node) serve(l *Link, nc gossh.NewChannel) {
	var h Handler
	switch {
	case !n.Holds(l): // no longer trusted; the link is about to end
	case l.Friend:
		h = n.FriendServices[nc.ChannelType()]
	default:
		h = n.Services[nc.ChannelType()]
	}
	if h == nil {
		nc.Reject(gossh.UnknownChannelType, "unknown service")
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	go gossh.DiscardRequests(reqs)
	// A fault in one answer, such as with something odd from the other device, must not end
	// all the rest.
	defer func() {
		if x := recover(); x != nil {
			n.log().Error("fault in a service", "service", nc.ChannelType(), "peer", l.Peer.Fingerprint(), "fault", x, "at", string(debug.Stack()))
		}
	}()
	h(l, ch, nc.ExtraData())
}

// Connect dials a trusted device and links to it.
func (n *Node) Connect(ctx context.Context, t Transport, peer identity.ID) (*Link, error) {
	if !n.known(peer) {
		return nil, errors.New("not a trusted device")
	}
	nc, err := t.Dial(ctx, peer)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { nc.Close() })
	fail := func(err error) (*Link, error) {
		nc.Close()
		return nil, errors.Join(ctx.Err(), err)
	}

	conf, friend := n.clientConfig(peer), n.friend(peer)
	if friend && n.Claim != nil {
		// The other side sees this only after proving that it is that device.
		conf.User = cmp.Or(n.Claim(peer), conf.User)
	}
	conn, chans, reqs, err := gossh.NewClientConn(nc, t.Name(), conf)
	if err != nil {
		return fail(err)
	}
	l := &Link{Peer: peer, Friend: friend, Via: t.Name(), Outgoing: true, conn: conn, done: make(chan struct{})}
	go func() {
		for r := range reqs {
			r.Reply(r.Type == keepaliveRequest, nil)
		}
	}()
	go func() {
		for c := range chans {
			go n.serve(l, c)
		}
	}()
	// The listening side registers the link when it gets this, which also
	// tells us it is ready.
	ok, _, err := conn.SendRequest(helloRequest, true, nil)
	if err != nil {
		return fail(err)
	}
	if !ok {
		return fail(ErrDuplicate)
	}
	if !stop() {
		return fail(errors.New("timed out"))
	}
	if err := n.add(l); err != nil {
		return fail(err)
	}
	return l, nil
}

// SetGuest lets devices that are not trusted connect to Serve, but only to open
// GuestService. nil, as at the start, keeps them out.
func (n *Node) SetGuest(g Guest) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.guest = g
}

func (n *Node) guests() Guest {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.guest
}

// Visit opens GuestService on a device that need not be trusted, and need not
// trust this one. It must have the key of peer. The
// error is ErrRefused if it is there but not letting guests in. Closing the channel ends the
// connection.
func (n *Node) Visit(ctx context.Context, t Transport, peer identity.ID) (Channel, error) {
	nc, err := t.Dial(ctx, peer)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { nc.Close() })
	fail := func(err error) (Channel, error) {
		nc.Close()
		return nil, errors.Join(ctx.Err(), err)
	}
	conf := n.clientConfig(peer)
	check, there := conf.HostKeyCallback, false
	conf.HostKeyCallback = func(host string, a net.Addr, k gossh.PublicKey) error {
		err := check(host, a, k)
		there = err == nil
		return err
	}
	conn, chans, reqs, err := gossh.NewClientConn(nc, t.Name(), conf)
	if err != nil {
		if there && ctx.Err() == nil {
			err = fmt.Errorf("%w (%v)", ErrRefused, err)
		}
		return fail(err)
	}
	go gossh.DiscardRequests(reqs)
	go func() {
		for c := range chans {
			c.Reject(gossh.Prohibited, "not linked")
		}
	}()
	ch, creqs, err := conn.OpenChannel(GuestService, nil)
	if err != nil {
		err = fmt.Errorf("%w (%v)", ErrRefused, err)
		return fail(err)
	}
	go gossh.DiscardRequests(creqs)
	if !stop() {
		return fail(errors.New("timed out"))
	}
	return visit{ch, conn}, nil
}

type visit struct {
	Channel
	conn gossh.Conn
}

func (v visit) Close() error { return errors.Join(v.Channel.Close(), v.conn.Close()) }

func (n *Node) clientConfig(peer identity.ID) *gossh.ClientConfig {
	return &gossh.ClientConfig{
		User:              "device",
		Auth:              []gossh.AuthMethod{gossh.PublicKeys(n.Signer)},
		HostKeyAlgorithms: []string{gossh.KeyAlgoED25519},
		HostKeyCallback:   gossh.FixedHostKey(peer.SSH()),
	}
}

// Serve accepts links from trusted devices until ctx ends or ln fails. It
// closes the links it accepted when it returns.
func (n *Node) Serve(ctx context.Context, via string, ln net.Listener) error {
	srv := n.server(via, handshakeTimeout, n.admit)
	stop := context.AfterFunc(ctx, func() {
		// If srv.Serve has not started yet, srv.Close has no effect on it.
		ln.Close()
		srv.Close()
	})
	defer stop()
	defer srv.Close()
	err := srv.Serve(ln)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// admit decides whether to talk to a device at all.
func (n *Node) admit(id identity.ID, claim string) bool {
	return n.known(id) || n.Vouched != nil && n.Vouched(id, claim) && n.known(id) || n.guests() != nil
}

// ServeOne accepts links from one trusted device only, until ln is closed.
// Unlike with Serve, links stay up after it returns.
func (n *Node) ServeOne(via string, ln net.Listener, peer identity.ID, handshake time.Duration) {
	srv := n.server(via, handshake, func(id identity.ID, _ string) bool { return id == peer && n.known(id) })
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go srv.HandleConn(c)
	}
}

// ServeGuests is like ServeOne, for all trusted devices and guests.
func (n *Node) ServeGuests(via string, ln net.Listener, handshake time.Duration) {
	srv := n.server(via, handshake, n.admit)
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go srv.HandleConn(c)
	}
}

// server sets up the accepting side of the SSH protocol.
func (n *Node) server(via string, handshake time.Duration, allowed func(id identity.ID, claim string) bool) *ssh.Server {
	type linkContextKey struct{}
	type connContextKey struct{}
	return &ssh.Server{
		HostSigners:      []ssh.Signer{n.Signer},
		HandshakeTimeout: handshake,
		PublicKeyHandler: func(c ssh.Context, k ssh.PublicKey) bool {
			id, err := identity.FromSSH(k)
			if err != nil || !allowed(id, c.User()) {
				return false
			}
			if nc, ok := c.Value(connContextKey{}).(net.Conn); ok && !n.known(id) {
				time.AfterFunc(guestTimeout, func() {
					if c.Value(linkContextKey{}) == nil {
						nc.Close()
					}
				})
			}
			return true
		},
		ConnCallback: func(c ssh.Context, nc net.Conn) net.Conn {
			c.SetValue(connContextKey{}, nc)
			return nc
		},
		ConnectionFailedCallback: func(c net.Conn, err error) {
			if !errors.Is(err, io.EOF) {
				n.log().Info("connection refused", "via", via, "from", c.RemoteAddr(), "reason", err)
			}
		},
		RequestHandlers: map[string]ssh.RequestHandler{
			helloRequest: func(c ssh.Context, _ *ssh.Server, _ *gossh.Request) (bool, []byte) {
				if c.Value(linkContextKey{}) != nil {
					return false, nil // already said hello
				}
				k, _ := c.Value(ssh.ContextKeyPublicKey).(ssh.PublicKey)
				conn, _ := c.Value(ssh.ContextKeyConn).(*gossh.ServerConn)
				if k == nil || conn == nil {
					return false, nil
				}
				id, err := identity.FromSSH(k)
				if err != nil {
					return false, nil
				}
				if !n.known(id) {
					return false, nil // a guest
				}
				l := &Link{Peer: id, Friend: n.friend(id), Claim: c.User(), Via: via, conn: conn, done: make(chan struct{})}
				if n.add(l) != nil {
					return false, nil
				}
				c.SetValue(linkContextKey{}, l)
				return true, nil
			},
			keepaliveRequest: func(ssh.Context, *ssh.Server, *gossh.Request) (bool, []byte) {
				return true, nil
			},
		},
		ChannelHandlers: map[string]ssh.ChannelHandler{
			GuestService: func(_ *ssh.Server, conn *gossh.ServerConn, nc gossh.NewChannel, c ssh.Context) {
				k, _ := c.Value(ssh.ContextKeyPublicKey).(ssh.PublicKey)
				g := n.guests()
				if g == nil || k == nil {
					nc.Reject(gossh.Prohibited, "not pairing")
					return
				}
				id, err := identity.FromSSH(k)
				if err != nil {
					return
				}
				ch, reqs, err := nc.Accept()
				if err != nil {
					return
				}
				go gossh.DiscardRequests(reqs)
				g(id, ch)
				ch.Close()
				if !n.known(id) {
					conn.Close()
				}
			},
			"default": func(_ *ssh.Server, _ *gossh.ServerConn, nc gossh.NewChannel, c ssh.Context) {
				l, _ := c.Value(linkContextKey{}).(*Link)
				if l == nil {
					nc.Reject(gossh.Prohibited, "no hello")
					return
				}
				n.serve(l, nc)
			},
		},
	}
}
