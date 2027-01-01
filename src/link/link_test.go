package link_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/transport/tcp"
)

type device struct {
	*link.Node
	id    identity.ID
	tcp   *tcp.Transport
	links chan *link.Link
}

func echo(_ *link.Link, ch link.Channel, _ []byte) { io.Copy(ch, ch) }

func newDevice(t *testing.T, seed byte, trusts ...identity.ID) *device {
	t.Helper()
	s := make([]byte, ed25519.SeedSize)
	s[0] = seed
	signer, err := gossh.NewSignerFromKey(ed25519.NewKeyFromSeed(s))
	if err != nil {
		t.Fatal(err)
	}
	id, _ := identity.FromSSH(signer.PublicKey())
	d := &device{id: id, tcp: &tcp.Transport{ListenAddr: "127.0.0.1:0"}, links: make(chan *link.Link, 16)}
	d.Node = &link.Node{
		Signer: signer,
		Trusted: func(p identity.ID) bool {
			for _, q := range trusts {
				if p == q {
					return true
				}
			}
			return false
		},
		Services: map[string]link.Handler{"echo@v1": echo},
		OnLink:   func(l *link.Link) { d.links <- l },
	}
	return d
}

func idOf(t *testing.T, seed byte) identity.ID { return newDevice(t, seed).id }

func (d *device) listen(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	ln, err := d.tcp.Listen(ctx)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { d.Serve(ctx, "tcp", ln); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return ln.Addr().String()
}

func next(t *testing.T, d *device) *link.Link {
	t.Helper()
	select {
	case l := <-d.links:
		return l
	case <-time.After(5 * time.Second):
		t.Fatal("no link")
		return nil
	}
}

func checkEcho(t *testing.T, l *link.Link) {
	t.Helper()
	ch, err := l.Open("echo@v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	ch.Write([]byte("hello"))
	ch.CloseWrite()
	if b, err := io.ReadAll(ch); string(b) != "hello" || err != nil {
		t.Fatalf("got %q, %v", b, err)
	}
}

func pair(t *testing.T) (a, b *device) {
	a, b = newDevice(t, 1, idOf(t, 2)), newDevice(t, 2, idOf(t, 1))
	a.tcp.SetAddr(b.id, b.listen(t))
	b.tcp.SetAddr(a.id, a.listen(t))
	return
}

func TestBothSidesOpenAndRefuse(t *testing.T) {
	a, b := pair(t)
	if _, err := a.Connect(t.Context(), a.tcp, b.id); err != nil {
		t.Fatal(err)
	}
	la, lb := next(t, a), next(t, b)
	if la.Peer != b.id || lb.Peer != a.id || !la.Outgoing || lb.Outgoing {
		t.Fatal("wrong link details")
	}
	for _, l := range []*link.Link{la, lb} {
		checkEcho(t, l)
		if _, err := l.Open("clipboard@v1", nil); !errors.Is(err, link.ErrRefused) {
			t.Fatalf("got %v, want ErrRefused", err)
		}
		checkEcho(t, l) // a refusal must not harm the link
	}
}

func TestStrangersAreRefused(t *testing.T) {
	b := newDevice(t, 2, idOf(t, 1))
	addr := b.listen(t)

	stranger := newDevice(t, 3, b.id)
	stranger.tcp.SetAddr(b.id, addr)
	if _, err := stranger.Connect(t.Context(), stranger.tcp, b.id); err == nil {
		t.Error("stranger was accepted")
	}
	// The right address with the wrong device behind it.
	a := newDevice(t, 1, idOf(t, 4))
	a.tcp.SetAddr(idOf(t, 4), addr)
	if _, err := a.Connect(t.Context(), a.tcp, idOf(t, 4)); err == nil {
		t.Error("accepted the wrong device")
	}
	// Never dial a device we do not trust.
	a.tcp.SetAddr(b.id, addr)
	if _, err := a.Connect(t.Context(), a.tcp, b.id); err == nil {
		t.Error("dialled an untrusted device")
	}
	if len(b.Links()) != 0 {
		t.Error("a refused connection became a link")
	}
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

func TestSimultaneousDialLeavesOneLink(t *testing.T) {
	for range 20 {
		a, b := pair(t)
		done := make(chan struct{}, 2)
		go func() { a.Connect(t.Context(), a.tcp, b.id); done <- struct{}{} }()
		go func() { b.Connect(t.Context(), b.tcp, a.id); done <- struct{}{} }()
		<-done
		<-done
		// Both must settle on the same, working link.
		waitFor(t, "one shared link", func() bool {
			la, lb := a.Links(), b.Links()
			return len(la) == 1 && len(lb) == 1 && la[0].Outgoing != lb[0].Outgoing
		})
		checkEcho(t, a.Links()[0])
		checkEcho(t, b.Links()[0])
	}
}

func TestReconnectReplacesOldLink(t *testing.T) {
	a, b := pair(t)
	first, err := a.Connect(t.Context(), a.tcp, b.id)
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.Connect(t.Context(), a.tcp, b.id)
	if err != nil {
		t.Fatal(err)
	}
	<-first.Done()
	checkEcho(t, second)
	waitFor(t, "one link each", func() bool { return len(a.Links()) == 1 && len(b.Links()) == 1 })
}

func TestLinkEndIsNoticed(t *testing.T) {
	a, b := pair(t)
	l, err := a.Connect(t.Context(), a.tcp, b.id)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	waitFor(t, "both sides to forget the link", func() bool { return !a.Linked(b.id, "tcp") && !b.Linked(a.id, "tcp") })
}

// stallable stops delivering data without closing, like a lost network.
type stallable struct {
	net.Conn
	stalled chan struct{}
}

func (s stallable) Read(p []byte) (int, error) {
	n, err := s.Conn.Read(p)
	select {
	case <-s.stalled:
		if err == nil {
			return s.Read(p) // drop it
		}
	default:
	}
	return n, err
}

type stallTransport struct {
	*tcp.Transport
	stalled chan struct{}
}

func (s stallTransport) Dial(ctx context.Context, p identity.ID) (net.Conn, error) {
	c, err := s.Transport.Dial(ctx, p)
	return stallable{c, s.stalled}, err
}

func TestKeepaliveClosesDeadLink(t *testing.T) {
	a, b := pair(t)
	a.Keepalive = 50 * time.Millisecond
	tr := stallTransport{a.tcp, make(chan struct{})}
	l, err := a.Connect(t.Context(), tr, b.id)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // several keepalives
	checkEcho(t, l)
	close(tr.stalled)
	select {
	case <-l.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("dead link was not closed")
	}
}

// Check finds a dead link without waiting for the next keepalive, and leaves others.
func TestCheck(t *testing.T) {
	a, b := pair(t)
	tr := stallTransport{a.tcp, make(chan struct{})}
	l, err := a.Connect(t.Context(), tr, b.id)
	if err != nil {
		t.Fatal(err)
	}
	a.Check(time.Second)
	time.Sleep(1500 * time.Millisecond)
	checkEcho(t, l)
	close(tr.stalled)
	a.Check(300 * time.Millisecond)
	select {
	case <-l.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("dead link was not closed")
	}
}

func TestConnectStopsWithContext(t *testing.T) {
	// Accepts connections but never speaks SSH.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	a := newDevice(t, 1, idOf(t, 2))
	a.tcp.SetAddr(idOf(t, 2), ln.Addr().String())
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := a.Connect(ctx, a.tcp, idOf(t, 2)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("did not stop promptly")
	}
}

// named gives a transport another name.
type named struct {
	*tcp.Transport
	name string
}

func (n named) Name() string { return n.name }

func TestOpenPrefersDirectLink(t *testing.T) {
	a, b := newDevice(t, 1, idOf(t, 2)), newDevice(t, 2, idOf(t, 1))
	used := make(chan string, 1)
	b.Services["which@v1"] = func(l *link.Link, _ link.Channel, _ []byte) { used <- l.Via }
	if _, err := a.Open(b.id, "which@v1", nil); !errors.Is(err, link.ErrNotLinked) {
		t.Fatalf("got %v, want ErrNotLinked", err)
	}
	links := map[string]*link.Link{}
	for _, via := range []string{"tor", "lan"} {
		ln, err := b.tcp.Listen(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		go b.ServeOne(via, ln, a.id, time.Second)
		defer ln.Close()
		a.tcp.SetAddr(b.id, ln.Addr().String())
		l, err := a.Connect(t.Context(), named{a.tcp, via}, b.id)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		links[via] = l
	}
	for _, want := range []string{"lan", "tor"} {
		ch, err := a.Open(b.id, "which@v1", nil)
		if err != nil {
			t.Fatal(err)
		}
		ch.Close()
		if got := <-used; got != want {
			t.Fatalf("used %s, want %s", got, want)
		}
		links["lan"].Close() // the second round must fall back to Tor
		<-links["lan"].Done()
	}
}

func TestGuests(t *testing.T) {
	host := newDevice(t, 1)
	guest := newDevice(t, 2) // neither trusts the other
	guest.tcp.SetAddr(host.id, host.listen(t))
	if _, err := guest.Visit(t.Context(), guest.tcp, host.id); err == nil {
		t.Fatal("let in while not pairing")
	}
	host.SetGuest(func(peer identity.ID, ch link.Channel) {
		if peer != guest.id {
			t.Error("wrong guest")
		}
		io.Copy(ch, ch)
	})
	ch, err := guest.Visit(t.Context(), guest.tcp, host.id)
	if err != nil {
		t.Fatal(err)
	}
	ch.Write([]byte("hi"))
	b := make([]byte, 2)
	if _, err := io.ReadFull(ch, b); err != nil || string(b) != "hi" {
		t.Errorf("%q %v", b, err)
	}
	ch.Close()
	// Nothing else is open to a guest, even one that trusts the host.
	pushy := newDevice(t, 2, host.id)
	pushy.tcp.SetAddr(host.id, host.listen(t))
	if _, err := pushy.Connect(t.Context(), pushy.tcp, host.id); err == nil || len(host.Links()) != 0 {
		t.Error("a guest got a link")
	}
	raw := rawClient(t, host.listen(t))
	for _, s := range []string{"echo@v1", "session", "direct-tcpip"} {
		if _, _, err := raw.OpenChannel(s, nil); err == nil {
			t.Error("a guest opened", s)
		}
	}
	host.SetGuest(nil)
	if _, err := guest.Visit(t.Context(), guest.tcp, host.id); err == nil {
		t.Error("let in after pairing ended")
	}
	impostor := newDevice(t, 3)
	impostor.SetGuest(func(identity.ID, link.Channel) {})
	guest.tcp.SetAddr(host.id, impostor.listen(t))
	if _, err := guest.Visit(t.Context(), guest.tcp, host.id); err == nil {
		t.Error("talked to a device with another key")
	}
}

func rawClient(t *testing.T, addr string) gossh.Conn {
	t.Helper()
	s := make([]byte, ed25519.SeedSize)
	s[0] = 9
	signer, _ := gossh.NewSignerFromKey(ed25519.NewKeyFromSeed(s))
	c, err := gossh.Dial("tcp", addr, &gossh.ClientConfig{Auth: []gossh.AuthMethod{gossh.PublicKeys(signer)}, HostKeyCallback: gossh.InsecureIgnoreHostKey()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// Stopping in the same moment as starting must not leave it running. Many at
// once, as it depends on what runs first.
func TestServeStopsAtOnce(t *testing.T) {
	n := newDevice(t, 1)
	var wg sync.WaitGroup
	for range 3000 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		ctx, cancel := context.WithCancel(context.Background())
		wg.Go(func() { n.Serve(ctx, "test", ln) })
		go cancel()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still serving")
	}
}

// A link that comes up while a node is closed must not stay.
func TestCloseLeavesNoLink(t *testing.T) {
	a, b := pair(t)
	a.tcp.SetAddr(b.id, b.listen(t))
	b.tcp.SetAddr(a.id, a.listen(t))
	if _, err := a.Connect(t.Context(), a.tcp, b.id); err != nil {
		t.Fatal(err)
	}
	next(t, b)
	b.Close()
	waitFor(t, "links to end", func() bool { return len(a.Links()) == 0 })
	a.Connect(t.Context(), a.tcp, b.id)
	if _, err := b.Connect(t.Context(), b.tcp, a.id); err == nil {
		t.Error("a closed node connected")
	}
	waitFor(t, "new links to end", func() bool { return len(a.Links())+len(b.Links()) == 0 })
}

// Requests go on while links are replaced all the time.
func TestOpenDuringReplacement(t *testing.T) {
	a, b := pair(t)
	if _, err := a.Connect(t.Context(), a.tcp, b.id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "link", func() bool { return len(b.Links()) == 1 })
	go func() {
		for _, d := range []*device{a, b} {
			go func() {
				for range d.links {
				}
			}()
		}
	}()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(3 * time.Millisecond):
				a.Connect(t.Context(), a.tcp, b.id)
			}
		}
	}()
	for i := range 1000 {
		ch, err := b.Open(a.id, "echo@v1", nil)
		if err != nil {
			t.Fatal(i, err)
		}
		ch.Close()
	}
	close(stop)
	<-done
}

// One bad answer does not end the program, nor the link.
func TestFault(t *testing.T) {
	a, b := pair(t)
	b.Services["fault@v1"] = func(*link.Link, link.Channel, []byte) { panic("oh no") }
	l, err := a.Connect(t.Context(), a.tcp, b.id)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		ch, err := l.Open("fault@v1", nil)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := ch.Read(make([]byte, 1)); n != 0 || err == nil {
			t.Error(n, err)
		}
	}
	ch, err := l.Open("echo@v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	ch.Close()
}

// A friend may connect and use what is meant for friends, and nothing else.
func TestFriends(t *testing.T) {
	a, b := pair(t)
	echo := a.Services["echo@v1"]
	if echo == nil {
		t.Fatal("the test device has changed")
	}
	both := func(d *device, peer identity.ID) {
		d.Trusted = func(identity.ID) bool { return false }
		d.Friend = func(id identity.ID) bool { return id == peer }
		d.FriendServices = map[string]link.Handler{"friends@v1": echo}
		d.OnFriend, d.OnLink = d.OnLink, func(*link.Link) { t.Error("taken for an own device") }
	}
	both(a, b.id)
	both(b, a.id)
	a.Claim = func(to identity.ID) string { return "claim for " + to.Fingerprint() }
	if _, err := a.Connect(t.Context(), a.tcp, b.id); err != nil {
		t.Fatal(err)
	}
	la, lb := next(t, a), next(t, b)
	if !la.Friend || !lb.Friend || lb.Claim != "claim for "+b.id.Fingerprint() {
		t.Error(la, lb)
	}
	if len(a.Links())+len(b.Links()) != 0 || len(a.Friends()) != 1 || len(b.Friends()) != 1 {
		t.Error("friends are listed with own devices")
	}
	for _, l := range []*link.Link{la, lb} {
		if _, err := l.Open("echo@v1", nil); !errors.Is(err, link.ErrRefused) {
			t.Error("a friend used a service for own devices:", err)
		}
		ch, err := l.Open("friends@v1", nil)
		if err != nil {
			t.Fatal(err)
		}
		ch.Close()
	}
	// The trust is taken back: nothing more is served, even before the link ends.
	b.Friend = func(identity.ID) bool { return false }
	if _, err := la.Open("friends@v1", nil); !errors.Is(err, link.ErrRefused) {
		t.Error("still served:", err)
	}
	if b.Holds(lb) {
		t.Error("the link should end")
	}
}

// A new device of a friend may show who it belongs to.
func TestVouched(t *testing.T) {
	a, b := pair(t)
	b.Trusted = func(identity.ID) bool { return false }
	var known, asked atomic.Bool
	b.Friend = func(id identity.ID) bool { return id == a.id && known.Load() }
	b.Vouched = func(id identity.ID, claim string) bool {
		asked.Store(true)
		if id == a.id && claim == "mine" {
			known.Store(true)
		}
		return id == a.id // also for a wrong claim, which must not be enough
	}
	b.OnFriend = b.OnLink
	a.Friend, a.Trusted = a.Trusted, b.Trusted
	a.OnFriend = a.OnLink
	a.Claim = func(identity.ID) string { return "wrong" }
	if _, err := a.Connect(t.Context(), a.tcp, b.id); err == nil || !asked.Load() {
		t.Error("let in with a wrong claim", err)
	}
	a.Claim = func(identity.ID) string { return "mine" }
	if _, err := a.Connect(t.Context(), a.tcp, b.id); err != nil {
		t.Fatal(err)
	}
}
