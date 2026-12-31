package lan

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/transport/tcp"
)

func signer(t *testing.T, seed byte) (gossh.Signer, identity.ID) {
	t.Helper()
	b := make([]byte, ed25519.SeedSize)
	b[0] = seed
	s, err := gossh.NewSignerFromKey(ed25519.NewKeyFromSeed(b))
	if err != nil {
		t.Fatal(err)
	}
	id, err := identity.FromSSH(s.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	return s, id
}

func nets(ps ...string) func() []netip.Prefix {
	return func() (out []netip.Prefix) {
		for _, p := range ps {
			out = append(out, netip.MustParsePrefix(p))
		}
		return
	}
}

// pair links two devices over plain TCP, standing in for Tor.
func pair(t *testing.T, netA, netB func() []netip.Prefix) (a, b *Service, l *link.Link) {
	t.Helper()
	sa, ida := signer(t, 1)
	sb, idb := signer(t, 2)
	mk := func(s gossh.Signer, peer identity.ID, n func() []netip.Prefix) *Service {
		svc := &Service{Networks: n, FirstRetry: 50 * time.Millisecond, MaxRetry: 100 * time.Millisecond}
		svc.Node = &link.Node{
			Signer:  s,
			Trusted: func(id identity.ID) bool { return id == peer },
			Services: map[string]link.Handler{
				Name:      svc.Handle,
				"echo@v1": func(_ *link.Link, ch link.Channel, _ []byte) { io.Copy(ch, ch) },
			},
		}
		return svc
	}
	a, b = mk(sa, idb, netA), mk(sb, ida, netB)
	tr := &tcp.Transport{ListenAddr: "127.0.0.1:0"}
	ctx, cancel := context.WithCancel(t.Context())
	ln, err := tr.Listen(ctx)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { b.Node.Serve(ctx, "tcp", ln); close(done) }()
	t.Cleanup(func() {
		cancel()
		<-done
		for _, l := range append(a.Node.Links(), b.Node.Links()...) {
			l.Close()
		}
	})
	tr.SetAddr(idb, ln.Addr().String())
	if l, err = a.Node.Connect(ctx, tr, idb); err != nil {
		t.Fatal(err)
	}
	return a, b, l
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out waiting for " + what)
}

func lanLink(s *Service) *link.Link {
	for _, l := range s.Node.Links() {
		if l.Via == Via {
			return l
		}
	}
	return nil
}

func checkDirect(t *testing.T, a, b *Service) {
	t.Helper()
	waitFor(t, "a direct link on both sides", func() bool { return lanLink(a) != nil && lanLink(b) != nil })
	for _, s := range []*Service{a, b} {
		ch, err := lanLink(s).Open("echo@v1", nil)
		if err != nil {
			t.Fatal(err)
		}
		ch.Write([]byte("hi"))
		ch.CloseWrite()
		if got, _ := io.ReadAll(ch); string(got) != "hi" {
			t.Fatalf("got %q", got)
		}
	}
	if len(a.Node.Links()) != 2 {
		t.Fatal("the first link should stay as a fallback")
	}
}

func TestDirectLink(t *testing.T) {
	a, b, l := pair(t, nets("127.0.0.1/8"), nets("127.0.0.1/8"))
	if err := a.Negotiate(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	checkDirect(t, a, b)
	if !lanLink(a).Outgoing {
		t.Error("the asking device should have connected")
	}
}

func TestSwapsRolesWhenFirstDirectionFails(t *testing.T) {
	// a cannot see b's address, but b can see a's.
	a, b, l := pair(t, nets("127.0.0.1/32"), nets("127.0.0.2/8"))
	if err := a.Negotiate(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	checkDirect(t, a, b)
	if lanLink(a).Outgoing {
		t.Error("the answering device should have connected")
	}
}

func TestNoSharedNetwork(t *testing.T) {
	for name, n := range map[string][2]func() []netip.Prefix{
		"different": {nets("10.1.0.1/24"), nets("10.2.0.1/24")},
		"none":      {nets(), nets()},
	} {
		t.Run(name, func(t *testing.T) {
			a, b, l := pair(t, n[0], n[1])
			if err := a.Negotiate(t.Context(), l); !errors.Is(err, ErrNoRoute) {
				t.Fatalf("got %v, want ErrNoRoute", err)
			}
			if lanLink(a) != nil || lanLink(b) != nil {
				t.Fatal("made a direct link")
			}
			ch, err := l.Open("echo@v1", nil) // the first link must be unharmed
			if err != nil {
				t.Fatal(err)
			}
			ch.Close()
		})
	}
}

func TestPortClosesAndIsForOneDevice(t *testing.T) {
	a, b, l := pair(t, nets("127.0.0.1/8"), nets("127.0.0.1/8"))
	ch, err := l.Open(Name, nil)
	if err != nil {
		t.Fatal(err)
	}
	var m message
	if err := json.NewDecoder(ch).Decode(&m); err != nil || len(m.Offer) != 1 {
		t.Fatalf("got %+v, %v", m, err)
	}
	// A device b would normally trust, but did not invite to this port.
	sc, idc := signer(t, 3)
	trusted := b.Node.Trusted
	b.Node.Trusted = func(id identity.ID) bool { return id == idc || trusted(id) }
	c := &link.Node{Signer: sc, Trusted: func(identity.ID) bool { return true }}
	if _, err := c.Connect(t.Context(), address(m.Offer[0]), l.Peer); err == nil {
		t.Fatal("another device got in")
	}
	json.NewEncoder(ch).Encode(message{OK: true})
	waitFor(t, "the port to close", func() bool {
		c, err := net.Dial("tcp", m.Offer[0].String())
		if err == nil {
			c.Close()
		}
		return err != nil
	})
	_ = a
}

func TestIgnoresUnsafeOffers(t *testing.T) {
	a, _, l := pair(t, nets("127.0.0.1/8"), nets("127.0.0.1/8"))
	for _, s := range []string{"127.0.0.1:22", "192.0.2.1:40000", "0.0.0.0:40000", "[::1]:40000"} {
		start := time.Now()
		if a.dial(t.Context(), l.Peer, []netip.AddrPort{netip.MustParseAddrPort(s)}) {
			t.Errorf("%s: linked", s)
		}
		if time.Since(start) > time.Second {
			t.Errorf("%s: should not have been tried", s)
		}
	}
	if a.dial(t.Context(), l.Peer, make([]netip.AddrPort, 1000)) {
		t.Error("linked to empty addresses")
	}
}

func TestKeepRelinks(t *testing.T) {
	a, b, l := pair(t, nets("127.0.0.1/8"), nets("127.0.0.1/8"))
	done := make(chan struct{})
	go func() { a.Keep(t.Context(), l); close(done) }()
	checkDirect(t, a, b)
	first := lanLink(a)
	first.Close()
	waitFor(t, "a new direct link", func() bool { n := lanLink(a); return n != nil && n != first })
	checkDirect(t, a, b)
	l.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Keep did not stop with its link")
	}
}
