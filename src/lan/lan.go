// Package lan moves two linked devices onto their local network. They use an
// existing link, normally Tor, to agree on an address and a random port, then
// connect directly. Nothing is announced on the network, and both devices
// prove their keys again on the new connection.
package lan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"personalsync/identity"
	"personalsync/link"
)

const (
	// Name is the service name.
	Name = "lan@personalsync.v1"
	// Via is the transport name of links made here.
	Via = "lan"

	negotiateTimeout = 3 * time.Minute  // messages may be crossing Tor
	dialTimeout      = 5 * time.Second  // per address, on the local network
	handshakeTimeout = 15 * time.Second // likewise
	maxAddrs         = 16
)

// ErrNoRoute means neither device could reach the other directly.
var ErrNoRoute = errors.New("no direct route on the local network")

type Service struct {
	Node *link.Node
	Log  *slog.Logger
	// Networks returns this device's addresses with their network sizes. The
	// default asks the operating system.
	Networks func() []netip.Prefix
	// FirstRetry and MaxRetry limit how often Keep tries. Defaults are 30
	// seconds and 5 minutes.
	FirstRetry, MaxRetry time.Duration

	mu   sync.Mutex
	busy map[identity.ID]bool
}

// message is what the devices send each other. An offer lists where the sender
// is listening; otherwise it reports whether the direct link was made.
type message struct {
	Offer []netip.AddrPort `json:"offer,omitempty"`
	OK    bool             `json:"ok,omitempty"`
}

// The exchange. The asking device opens the channel, then:
//
//	answering -> asking   offer
//	asking -> answering   ok, or its own offer if it could not connect
//	answering -> asking   ok or not, only if it was sent an offer

// Negotiate asks the device at the other end of l to link directly.
func (s *Service) Negotiate(ctx context.Context, l *link.Link) error {
	ctx, cancel := context.WithTimeout(ctx, negotiateTimeout)
	defer cancel()
	ch, err := l.Open(Name, nil)
	if err != nil {
		return err
	}
	defer ch.Close()
	defer context.AfterFunc(ctx, func() { ch.Close() })()
	in, out := json.NewDecoder(io.LimitReader(ch, 1<<16)), json.NewEncoder(ch)

	var theirs message
	if err := in.Decode(&theirs); err != nil {
		return fmt.Errorf("reading offer: %w", errors.Join(ctx.Err(), err))
	}
	if s.dial(ctx, l.Peer, theirs.Offer) {
		return out.Encode(message{OK: true})
	}
	// Perhaps a firewall is in the way. Try the other direction.
	offer, stop := s.listen(l.Peer)
	defer stop()
	if err := out.Encode(message{Offer: offer}); err != nil {
		return err
	}
	var result message
	if err := in.Decode(&result); err != nil {
		return fmt.Errorf("reading result: %w", errors.Join(ctx.Err(), err))
	}
	if !result.OK {
		return ErrNoRoute
	}
	return nil
}

// Handle answers Negotiate. It is a link.Handler.
func (s *Service) Handle(l *link.Link, ch link.Channel, _ []byte) {
	if !s.claim(l.Peer) {
		return
	}
	defer s.release(l.Peer)
	ctx, cancel := context.WithTimeout(context.Background(), negotiateTimeout)
	defer cancel()
	defer context.AfterFunc(ctx, func() { ch.Close() })()
	in, out := json.NewDecoder(io.LimitReader(ch, 1<<16)), json.NewEncoder(ch)

	offer, stop := s.listen(l.Peer)
	defer stop()
	if err := out.Encode(message{Offer: offer}); err != nil {
		return
	}
	var reply message
	if err := in.Decode(&reply); err != nil || reply.OK {
		return
	}
	stop()
	out.Encode(message{OK: s.dial(ctx, l.Peer, reply.Offer)})
}

// claim allows one exchange at a time with each device.
func (s *Service) claim(peer identity.ID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[peer] {
		return false
	}
	if s.busy == nil {
		s.busy = map[identity.ID]bool{}
	}
	s.busy[peer] = true
	return true
}

func (s *Service) release(peer identity.ID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, peer)
}

// Keep holds a direct link to the device at the other end of l for as long as
// l lasts. Only the device that dialled l asks, so they do not both do it.
func (s *Service) Keep(ctx context.Context, l *link.Link) {
	if !l.Outgoing {
		return
	}
	first, most := s.FirstRetry, s.MaxRetry
	if first <= 0 {
		first = 30 * time.Second
	}
	if most <= 0 {
		most = 5 * time.Minute
	}
	log := s.log().With("peer", l.Peer.Fingerprint())
	check := time.NewTicker(min(first, 10*time.Second))
	defer check.Stop()

	var next time.Time
	var tried []netip.Prefix
	wait := first
	for {
		if direct := s.Node.Link(l.Peer, Via); direct != nil {
			wait, next = first, time.Time{}
			select { // nothing to do until it ends
			case <-ctx.Done():
				return
			case <-l.Done():
				return
			case <-direct.Done():
			}
		} else if nets := s.networks(); !time.Now().Before(next) || !slices.Equal(nets, tried) {
			// Try at once when this device has changed network.
			if !slices.Equal(nets, tried) {
				wait = first
			}
			tried = nets
			err := s.Negotiate(ctx, l)
			switch {
			case err == nil:
			case errors.Is(err, link.ErrRefused):
				log.Info("other device does not do direct links")
				return
			default:
				log.Info("no direct link, staying on Tor", "retry", wait, "reason", err)
			}
			next = time.Now().Add(wait)
			wait = min(wait*2, most)
		}
		select {
		case <-ctx.Done():
			return
		case <-l.Done():
			return
		case <-check.C:
		}
	}
}

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Log
}

func (s *Service) networks() []netip.Prefix {
	if s.Networks != nil {
		return s.Networks()
	}
	return systemNetworks()
}

// systemNetworks lists this device's addresses, leaving out loopback and
// link-local ones, which mean nothing to another device.
func systemNetworks() []netip.Prefix {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().IsGlobalUnicast() {
			out = append(out, p)
		}
	}
	return out
}

// local reports whether addr is on one of this device's own networks.
func (s *Service) local(addr netip.Addr) bool {
	addr = addr.Unmap()
	return slices.ContainsFunc(s.networks(), func(p netip.Prefix) bool { return p.Contains(addr) })
}

// listen waits for peer on a random port until stop is called, and returns
// the addresses to offer. It offers nothing if it cannot listen.
func (s *Service) listen(peer identity.ID) (offer []netip.AddrPort, stop func()) {
	nets := s.networks()
	if len(nets) == 0 {
		return nil, func() {}
	}
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		s.log().Warn("cannot listen on the local network", "err", err)
		return nil, func() {}
	}
	port := ln.Addr().(*net.TCPAddr).AddrPort().Port()
	for _, p := range nets[:min(len(nets), maxAddrs)] {
		offer = append(offer, netip.AddrPortFrom(p.Addr(), port))
	}
	go s.Node.ServeOne(Via, localListener{ln, s}, peer, handshakeTimeout)
	return offer, func() { ln.Close() }
}

// Invite listens for devices that are not trusted yet, until stop is called. See
// link.Node.SetGuest. offer is where they can connect.
func (s *Service) Invite(ctx context.Context) (offer []netip.AddrPort, stop func()) {
	nets := s.networks()
	ln, err := net.Listen("tcp", ":0")
	if err != nil || len(nets) == 0 {
		if err == nil {
			ln.Close()
		}
		return nil, func() {}
	}
	port := ln.Addr().(*net.TCPAddr).AddrPort().Port()
	for _, p := range nets[:min(len(nets), maxAddrs)] {
		offer = append(offer, netip.AddrPortFrom(p.Addr(), port))
	}
	go s.Node.ServeGuests(Via, localListener{ln, s}, handshakeTimeout)
	return offer, func() { ln.Close() }
}

// Visit connects to an address from Invite, if it is on the same network.
func (s *Service) Visit(ctx context.Context, peer identity.ID, offer []netip.AddrPort) (link.Channel, error) {
	err := ErrNoRoute
	for _, a := range offer[:min(len(offer), maxAddrs)] {
		if a.Port() < 1024 || !s.local(a.Addr()) {
			continue
		}
		actx, cancel := context.WithTimeout(ctx, dialTimeout+handshakeTimeout)
		ch, e := s.Node.Visit(actx, address(a), peer)
		cancel()
		if e == nil {
			return ch, nil
		}
		err = e
	}
	return nil, err
}

// Dial links to a trusted device at an address from Invite.
func (s *Service) Dial(ctx context.Context, peer identity.ID, offer []netip.AddrPort) bool {
	return s.dial(ctx, peer, offer)
}

// localListener drops connections from outside this device's networks.
type localListener struct {
	net.Listener
	s *Service
}

func (l localListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if a, ok := c.RemoteAddr().(*net.TCPAddr); ok && l.s.local(a.AddrPort().Addr()) {
			return c, nil
		}
		c.Close()
	}
}

// dial tries to link to peer at each offered address that is on one of this
// device's own networks. Others are ignored, so that a direct link never goes
// out over the internet.
func (s *Service) dial(ctx context.Context, peer identity.ID, offer []netip.AddrPort) bool {
	for _, a := range offer[:min(len(offer), maxAddrs)] {
		if a.Port() < 1024 || !s.local(a.Addr()) {
			continue
		}
		actx, cancel := context.WithTimeout(ctx, dialTimeout+handshakeTimeout)
		_, err := s.Node.Connect(actx, address(a), peer)
		cancel()
		if err == nil || errors.Is(err, link.ErrDuplicate) {
			return true
		}
		s.log().Debug("direct address failed", "addr", a, "err", err)
	}
	return false
}

// address is a transport that only dials one address.
type address netip.AddrPort

func (address) Name() string { return Via }

func (a address) Dial(ctx context.Context, _ identity.ID) (net.Conn, error) {
	d := net.Dialer{Timeout: dialTimeout}
	return d.DialContext(ctx, "tcp", netip.AddrPort(a).String())
}

func (address) Listen(context.Context) (net.Listener, error) {
	return nil, errors.ErrUnsupported
}
