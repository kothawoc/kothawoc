package fetch

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"personalsync/disk"
	"personalsync/mail"
	"personalsync/mail/account"
	"personalsync/mail/mailtest"
)

var arrived = time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("", 7200))

// certificate makes TLS settings for a server on 127.0.0.1, and for a client
// that trusts it.
func certificate(t *testing.T) (server, client *tls.Config) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{{127, 0, 0, 1}}}
	der, err := x509.CreateCertificate(rand.Reader, c, c, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, &tls.Config{RootCAs: pool}
}

type provider struct {
	t      *testing.T
	addr   string
	user   *imapmemserver.User
	client *tls.Config
	logins atomic.Int32
	broken atomic.Int32 // the number of a message that cannot be fetched
	silent atomic.Bool  // that is not said
}

type faulty struct {
	imapserver.SessionIMAP4rev2
	p *provider
}

func (s *faulty) Fetch(w *imapserver.FetchWriter, set imap.NumSet, o *imap.FetchOptions) error {
	uid := imap.UID(s.p.broken.Load())
	if uids, ok := set.(imap.UIDSet); ok && uid != 0 && uids.Contains(uid) && o.BodySection[0].Specifier == imap.PartSpecifierNone {
		if !s.p.silent.Load() {
			return &imap.Error{Type: imap.StatusResponseTypeNo, Text: "cannot open message"}
		}
		l, _ := uids.Nums()
		var rest imap.UIDSet
		for _, u := range l {
			if u != uid {
				rest.AddNum(u)
			}
		}
		if set = rest; len(rest) == 0 {
			return nil
		}
	}
	return s.SessionIMAP4rev2.Fetch(w, set, o)
}

func newProvider(t *testing.T, starttls bool, caps imap.CapSet) *provider {
	p := &provider{t: t, user: imapmemserver.NewUser("ann", "secret")}
	for _, f := range []string{"INBOX", "Sent"} {
		if err := p.user.Create(f, nil); err != nil {
			t.Fatal(err)
		}
	}
	mem := imapmemserver.New()
	mem.AddUser(p.user)
	server, client := certificate(t)
	p.client = client
	o := &imapserver.Options{Caps: caps, NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
		p.logins.Add(1)
		return &faulty{mem.NewSession().(imapserver.SessionIMAP4rev2), p}, nil, nil
	}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.addr = ln.Addr().String()
	if starttls {
		o.TLSConfig = server
	} else {
		ln = tls.NewListener(ln, server)
	}
	s := imapserver.New(o)
	go s.Serve(ln)
	t.Cleanup(func() { s.Close() })
	return p
}

func (p *provider) add(folder, subject string, flags ...imap.Flag) {
	p.t.Helper()
	b := mailtest.Text(subject)
	if _, err := p.user.Append(folder, strings.NewReader(b), &imap.AppendOptions{Time: arrived, Flags: flags}); err != nil {
		p.t.Fatal(err)
	}
}

func (p *provider) account() account.Account {
	return account.Account{Name: "work", Protocol: "imap", Server: p.addr, Security: "tls", User: "ann", Password: "secret",
		Folders: []account.Folder{{Remote: "INBOX", Local: "Inbox"}, {Remote: "Sent", Local: "Sent"}}}
}

func newDevice(t *testing.T, n byte, client *tls.Config) (*mailtest.Device, *Fetcher) {
	m := mailtest.NewMemory()
	d := mailtest.NewDevice(t, n, m, m)
	progress, err := disk.Plain(filepath.Join(d.Dir, "sync"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { progress.Close() })
	return d, &Fetcher{Files: d.Files, Progress: progress, TLS: client, Every: 50 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(t.Output(), nil))}
}

// once fetches until there is nothing new.
func (f *Fetcher) once(t *testing.T, a account.Account) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	p, err := f.load(a)
	if err != nil {
		t.Fatal(err)
	}
	if a.Protocol == "pop3" {
		return f.pop3(ctx, a, p, f.Log)
	}
	c, err := f.connect(ctx, a, func() {})
	if err != nil {
		return err
	}
	defer c.Close()
	for _, folder := range a.Folders {
		if err := f.folder(c, a, folder, p, nil, f.Log); err != nil {
			return err
		}
	}
	return nil
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func messages(t *testing.T, ds ...*mailtest.Device) []string {
	t.Helper()
	mailtest.Settle(t, ds...)
	return slices.DeleteFunc(mailtest.Same(t, ds...), func(l string) bool { return !strings.Contains(l, ": ") })
}

func expect(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestIMAP(t *testing.T) {
	p := newProvider(t, false, nil)
	p.add("INBOX", "one")
	p.add("INBOX", "two", imap.FlagSeen, imap.FlagDeleted)
	p.add("Sent", "three", imap.FlagSeen)
	a, fa := newDevice(t, 1, p.client)
	b, fb := newDevice(t, 2, p.client)
	acc := p.account()

	// Both fetch before they have heard of each other.
	ok(t, fa.once(t, acc))
	ok(t, fb.once(t, acc))
	ok(t, fa.once(t, acc))
	expect(t, messages(t, a, b), "Inbox: one []", `Inbox: two [\seen]`, `Sent: three [\seen]`)
	if a.Count("messages") != 3 || a.Count("state") != 3 {
		t.Error("something was stored twice")
	}
}

func TestLateDeviceUndoesNothing(t *testing.T) {
	p := newProvider(t, false, nil)
	a, fa := newDevice(t, 1, p.client)
	b, fb := newDevice(t, 2, p.client)
	acc := p.account()
	for _, s := range []string{"moved", "deleted", "read", "untouched"} {
		p.add("INBOX", s)
	}
	ok(t, fa.once(t, acc))
	ok(t, a.Sync.Sync())
	ok(t, a.Move("Inbox", "moved", "Trash"))
	ok(t, a.Delete("Inbox", "deleted"))
	ok(t, a.Flag("Inbox", "read", `\Seen`, true))
	ok(t, a.Sync.Sync())

	// b was off. It fetches the same mail before it hears from a.
	ok(t, fb.once(t, acc))
	ok(t, b.Sync.Sync())
	if l, _ := b.View(); !slices.Contains(l, "Inbox: deleted []") {
		t.Fatal("b did not fetch by itself")
	}
	expect(t, messages(t, a, b), `Inbox: read [\seen]`, "Inbox: untouched []", "Trash: moved []")

	// Losing track of progress, or a server that numbers its mail again, must
	// not bring anything back or double it.
	ok(t, fa.Progress.Remove(progressFile(acc)))
	ok(t, fa.once(t, acc))
	ok(t, p.user.Rename("INBOX", "old", nil))
	ok(t, p.user.Create("INBOX", nil))
	for _, s := range []string{"deleted", "new", "moved"} {
		p.add("INBOX", s)
	}
	ok(t, fa.once(t, acc))
	ok(t, fb.once(t, acc))
	expect(t, messages(t, a, b), "Inbox: new []", `Inbox: read [\seen]`, "Inbox: untouched []", "Trash: moved []")
}

func TestManyAndUnchanged(t *testing.T) {
	p := newProvider(t, false, nil)
	for i := range 450 {
		p.add("INBOX", fmt.Sprintf("m%03d", i))
	}
	d, f := newDevice(t, 1, p.client)
	ok(t, f.once(t, p.account()))
	if got := messages(t, d); len(got) != 450 {
		t.Fatalf("%d messages", len(got))
	}
	s, err := p.user.Status("INBOX", &imap.StatusOptions{NumMessages: true, NumUnseen: true})
	if err != nil || *s.NumMessages != 450 || *s.NumUnseen != 450 {
		t.Errorf("the account was changed: %+v %v", s, err)
	}
}

// The whole thing, with an account added while running, and new mail.
func TestRun(t *testing.T) {
	for name, caps := range map[string]imap.CapSet{
		"idle":    {imap.CapIMAP4rev1: {}, imap.CapIdle: {}},
		"no idle": {imap.CapIMAP4rev1: {}},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvider(t, name == "no idle", caps) // and once with STARTTLS
			d, f := newDevice(t, 1, p.client)
			if name == "idle" {
				f.Every = time.Hour // so that only the server's hint can be quick
			}
			ctx, stop := context.WithCancel(t.Context())
			var wg sync.WaitGroup
			wg.Go(func() { f.Run(ctx) })
			defer wg.Wait()
			defer stop()

			self, err := disk.Plain(d.Files.Folder())
			ok(t, err)
			defer self.Close()
			acc := p.account()
			if name == "no idle" {
				acc.Security = "starttls"
			}
			ok(t, account.Save(self, acc, "secret"))
			if l, err := account.Load(self); err != nil || len(l) != 1 || l[0].Password != "secret" || l[0].Name != "work" {
				t.Fatalf("%+v %v", l, err)
			}
			ok(t, d.Files.Scan(ctx))
			has := func(s string) func() bool {
				return func() bool {
					ok(t, d.Sync.Sync())
					l, _ := d.View()
					return slices.Contains(l, s)
				}
			}
			p.add("INBOX", "first")
			until(t, has("Inbox: first []"))
			time.Sleep(300 * time.Millisecond)
			p.add("INBOX", "second")
			until(t, has("Inbox: second []"))
			if n := p.logins.Load(); name == "idle" && n != 1 {
				t.Errorf("connected %d times", n)
			}

			ok(t, account.Remove(self, "work"))
			ok(t, d.Files.Scan(ctx))
			time.Sleep(1500 * time.Millisecond)
			p.add("INBOX", "third")
			time.Sleep(500 * time.Millisecond)
			if has("Inbox: third []")() {
				t.Error("still fetching after the account was removed")
			}
		})
	}
}

// After sleep it does not wait for its time, nor for a server that has gone away.
func TestWakes(t *testing.T) {
	old := networkBack
	networkBack = 10 * time.Millisecond
	defer func() { networkBack = old }()
	for name, caps := range map[string]imap.CapSet{"idle": {imap.CapIMAP4rev1: {}, imap.CapIdle: {}}, "no idle": {imap.CapIMAP4rev1: {}}} {
		t.Run(name, func(t *testing.T) {
			p := newProvider(t, false, caps)
			d, f := newDevice(t, 1, p.client)
			f.Every = time.Hour
			var mu sync.Mutex
			woken := make(chan struct{})
			f.Wakes = func() <-chan struct{} { mu.Lock(); defer mu.Unlock(); return woken }
			ctx, stop := context.WithCancel(t.Context())
			var wg sync.WaitGroup
			wg.Go(func() { f.Run(ctx) })
			defer wg.Wait()
			defer stop()
			self, err := disk.Plain(d.Files.Folder())
			ok(t, err)
			defer self.Close()
			ok(t, account.Save(self, p.account(), "secret"))
			ok(t, d.Files.Scan(ctx))
			for n := range int32(3) {
				until(t, func() bool { return p.logins.Load() == n+1 })
				time.Sleep(200 * time.Millisecond)
				mu.Lock()
				close(woken)
				woken = make(chan struct{})
				mu.Unlock()
			}
		})
	}
}

func until(t *testing.T, f func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !f(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("did not happen")
		}
	}
}

func TestRefused(t *testing.T) {
	p := newProvider(t, false, nil)
	_, f := newDevice(t, 1, p.client)
	acc := p.account()
	acc.Password = "wrong"
	if err := f.once(t, acc); err == nil || !strings.Contains(err.Error(), errLogin.Error()) {
		t.Error("wrong password:", err)
	}
	f.TLS = nil
	if err := f.once(t, p.account()); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Error("untrusted certificate:", err)
	}
}

// pop3Server has one mailbox, and fails the test if anything is deleted.
func pop3Server(t *testing.T, tlsConf *tls.Config, list func() []string) string {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", tlsConf)
	ok(t, err)
	t.Cleanup(func() { ln.Close() })
	serve := func(c net.Conn) {
		defer c.Close()
		msgs := list()
		fmt.Fprint(c, "+OK hello\r\n")
		pass := false
		for in := bufio.NewScanner(c); in.Scan(); {
			f := strings.Fields(in.Text())
			n := 0
			if len(f) > 1 {
				fmt.Sscan(f[1], &n)
			}
			multi := func(s string) {
				s = strings.ReplaceAll("\r\n"+s, "\r\n.", "\r\n..")
				io.WriteString(c, "+OK"+s+".\r\n")
			}
			switch cmd := f[0]; {
			case cmd == "USER" || cmd == "NOOP" || cmd == "QUIT":
				fmt.Fprint(c, "+OK\r\n")
			case cmd == "PASS":
				if pass = f[1] == "secret"; pass {
					fmt.Fprint(c, "+OK\r\n")
				} else {
					fmt.Fprint(c, "-ERR no\r\n")
				}
			case !pass:
				fmt.Fprint(c, "-ERR log in\r\n")
			case cmd == "UIDL" || cmd == "LIST":
				s := ""
				for i, m := range msgs {
					if cmd == "UIDL" {
						s += fmt.Sprintf("%d id%x\r\n", i+1, len(m))
					} else {
						s += fmt.Sprintf("%d %d\r\n", i+1, len(m))
					}
				}
				multi(s)
			case cmd == "TOP":
				h, _, _ := strings.Cut(msgs[n-1], "\r\n\r\n")
				multi(h + "\r\n\r\n")
			case cmd == "RETR":
				multi(msgs[n-1])
			default:
				t.Errorf("unexpected command %q", in.Text())
				return
			}
		}
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return ln.Addr().String()
}

func TestPOP3(t *testing.T) {
	server, client := certificate(t)
	msgs := []string{mailtest.Text("one"), "Received: from x by y; Wed, 4 Mar 2026 05:06:07 +0200 (EET)\r\n" + mailtest.Text("dots") + ".\r\n..end\r\n"}
	var mu sync.Mutex
	addr := pop3Server(t, server, func() []string { mu.Lock(); defer mu.Unlock(); return msgs })
	acc := account.Account{Name: "pop", Protocol: "pop3", Server: addr, Security: "tls", User: "ann", Password: "secret"}
	a, fa := newDevice(t, 1, client)
	b, fb := newDevice(t, 2, client)
	ok(t, fa.once(t, acc))
	ok(t, fb.once(t, acc))
	mailtest.Settle(t, a, b)
	if a.Count("messages") != 2 || a.Count("state") != 2 || b.Count("state") != 2 {
		t.Fatal("wrong number of files")
	}
	found := false
	for _, r := range a.Files.List(mail.Root + "/messages") {
		c, _, _ := a.Files.Read(r.Path)
		found = found || string(c) == msgs[1]
	}
	if !found {
		t.Error("the message was changed on the way")
	}
	if got := received([]byte(msgs[1])); !got.Equal(arrived) {
		t.Error("received", got)
	}
	ok(t, a.Delete("Inbox", "one"))
	mu.Lock()
	msgs = append(msgs, mailtest.Text("three more"))
	mu.Unlock()
	ok(t, fa.once(t, acc))
	ok(t, fb.once(t, acc))
	mailtest.Settle(t, a, b)
	mailtest.Same(t, a, b)
	if a.Count("state") != 2 {
		t.Error("wrong number of messages after a deletion")
	}
	acc.Password = "wrong"
	if err := fa.once(t, acc); err == nil || !strings.Contains(err.Error(), errLogin.Error()) {
		t.Error("wrong password:", err)
	}
}

func TestOnlyRecent(t *testing.T) {
	p := newProvider(t, false, nil)
	p.add("INBOX", "old one")
	recent := func(s string) {
		_, err := p.user.Append("INBOX", strings.NewReader(mailtest.Text(s)), &imap.AppendOptions{Time: time.Now().Add(-time.Hour)})
		ok(t, err)
	}
	recent("new one")
	a, fa := newDevice(t, 1, p.client)
	acc := p.account()
	acc.Days = 30
	ok(t, fa.once(t, acc))
	if n := a.Count("state"); n != 1 {
		t.Fatal(n, "messages")
	}
	recent("newer")
	ok(t, fa.once(t, acc))
	if n := a.Count("state"); n != 2 {
		t.Fatal(n, "messages")
	}
	acc.Days = 7
	ok(t, fa.once(t, acc))
	acc.Days = 0
	ok(t, fa.once(t, acc))
	if n := a.Count("state"); n != 3 {
		t.Fatal(n, "messages after asking for all")
	}

	server, client := certificate(t)
	now := time.Now().Add(-time.Hour).Format(time.RFC1123Z)
	msgs := []string{"Received: by x; Wed, 4 Mar 2020 05:06:07 +0200\r\n" + mailtest.Text("old"), "Received: by x; " + now + "\r\n" + mailtest.Text("new")}
	addr := pop3Server(t, server, func() []string { return msgs })
	pop := account.Account{Name: "pop", Protocol: "pop3", Server: addr, Security: "tls", User: "ann", Password: "secret", Days: 30}
	b, fb := newDevice(t, 2, client)
	ok(t, fb.once(t, pop))
	if n := b.Count("state"); n != 1 {
		t.Fatal(n, "messages by POP3")
	}
	pop.Days = 0
	ok(t, fb.once(t, pop))
	if n := b.Count("state"); n != 2 {
		t.Fatal(n, "messages by POP3 after asking for all")
	}
}

func TestThroughTor(t *testing.T) {
	p := newProvider(t, false, nil)
	p.add("INBOX", "one")
	a, fa := newDevice(t, 1, p.client)
	acc := p.account()
	real := acc.Server
	acc.Tor = true
	if err := fa.once(t, acc); !errors.Is(err, account.ErrNoTor) || p.logins.Load() != 0 {
		t.Fatal("connected without Tor", err)
	}
	var asked string
	fa.Tor = func(ctx context.Context, addr string) (net.Conn, error) {
		asked = addr
		return (&net.Dialer{}).DialContext(ctx, "tcp", real)
	}
	ok(t, fa.once(t, acc))
	if asked != acc.Server || a.Count("state") != 1 {
		t.Error(asked)
	}
}
