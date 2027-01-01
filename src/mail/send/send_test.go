package send

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/mail"
	"personalsync/mail/account"
	"personalsync/mail/mailtest"
	"personalsync/mail/sign"
)

// provider is a mail provider. Recipients can start with "no" (refused),
// "later" (refused for now) or "drop" (the connection breaks).
type provider struct {
	addr string
	mu   sync.Mutex
	got  []string // "recipient: subject"
	last string
	open bool          // no longer refuses "later"
	hold chan struct{} // mail to "slow" waits for it
}

type visit struct {
	p  *provider
	ok bool
	to []string
}

func (v *visit) AuthMechanisms() []string { return []string{"PLAIN"} }
func (v *visit) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, u, p string) error {
		if v.ok = p == "secret"; !v.ok {
			return smtp.ErrAuthFailed
		}
		return nil
	}), nil
}
func (v *visit) Reset()        { v.to = nil }
func (v *visit) Logout() error { return nil }
func (v *visit) Mail(string, *smtp.MailOptions) error {
	if !v.ok {
		return smtp.ErrAuthRequired
	}
	return nil
}
func (v *visit) Rcpt(to string, _ *smtp.RcptOptions) error {
	v.p.mu.Lock()
	defer v.p.mu.Unlock()
	switch {
	case strings.HasPrefix(to, "no"):
		return &smtp.SMTPError{Code: 550, Message: "unknown user"}
	case strings.HasPrefix(to, "later") && !v.p.open:
		return &smtp.SMTPError{Code: 450, Message: "greylisted"}
	}
	v.to = append(v.to, to)
	return nil
}
func (v *visit) Data(r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if strings.HasPrefix(v.to[0], "slow") {
		<-v.p.hold
	}
	v.p.mu.Lock()
	defer v.p.mu.Unlock()
	if strings.HasPrefix(v.to[0], "drop") && !v.p.open {
		return &smtp.SMTPError{Code: 451, Message: "try again"}
	}
	_, s, _ := strings.Cut(string(b), "Subject: ")
	s, _, _ = strings.Cut(s, "\r\n")
	for _, to := range v.to {
		v.p.got = append(v.p.got, to+": "+s)
	}
	v.p.last = string(b)
	return nil
}

func (p *provider) list() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	l := slices.Clone(p.got)
	slices.Sort(l)
	return l
}

func newProvider(t *testing.T, security string, conf *tls.Config) *provider {
	p := &provider{}
	srv := smtp.NewServer(smtp.BackendFunc(func(*smtp.Conn) (smtp.Session, error) { return &visit{p: p}, nil }))
	srv.Domain, srv.AllowInsecureAuth = "localhost", security == "none"
	srv.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, 0)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	p.addr = ln.Addr().String()
	switch security {
	case "tls":
		ln = tls.NewListener(ln, conf)
	case "starttls":
		srv.TLSConfig = conf
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return p
}

func certificate(t *testing.T) (server, client *tls.Config) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ok(t, err)
	c := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{{127, 0, 0, 1}}}
	der, err := x509.CreateCertificate(rand.Reader, c, c, key.Public(), key)
	ok(t, err)
	parsed, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, &tls.Config{RootCAs: pool}
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type device struct {
	*mailtest.Device
	*Sender
	t    *testing.T
	self disk.FS
	addr string
	stop func()
	id   identity.ID
}

func newDevice(t *testing.T, n byte, client *tls.Config) *device {
	m := mailtest.NewMemory()
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = n
	key := ed25519.NewKeyFromSeed(seed)
	d := &device{t: t, Device: mailtest.NewDevice(t, n, m, m), id: identity.ID(key.Public().(ed25519.PublicKey))}
	d.Sender = &Sender{Files: d.Device.Files, Self: d.id, TLS: client, Log: slog.New(slog.NewTextHandler(t.Output(), nil)),
		Sign:  func(b []byte) ([]byte, error) { return sign.Sign(b, key) },
		Name:  func(id identity.ID) string { return id.Onion()[:8] },
		Pause: func(int) time.Duration { return 150 * time.Millisecond }}
	var err error
	d.self, err = disk.Plain(d.Device.Files.Folder())
	ok(t, err)
	t.Cleanup(func() { d.self.Close() })
	d.start()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	d.addr = ln.Addr().String()
	go d.Serve(ln, "me", "local password")
	t.Cleanup(func() { ln.Close(); d.stop() })
	return d
}

func (d *device) start() {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { d.Run(ctx) })
	d.stop = func() { cancel(); wg.Wait() }
}

func (d *device) outside(f func(disk.FS) error) {
	d.t.Helper()
	ok(d.t, f(d.self))
	ok(d.t, d.Device.Files.Scan(d.t.Context()))
}

func (d *device) account(name string, p *provider, security string, change func(*account.Account), addresses ...string) {
	d.t.Helper()
	a := account.Account{Name: name, User: name, Send: account.Send{Server: p.addr, Security: security}, Addresses: addresses}
	if change != nil {
		change(&a)
	}
	if a.Password == "" {
		a.Password = "secret"
	}
	d.outside(func(fs disk.FS) error { return account.Save(fs, a, a.Password) })
}

func (d *device) submit(from, subject string, to ...string) error {
	c, err := smtp.Dial(d.addr)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Auth(sasl.NewPlainClient("", "me", "local password")); err != nil {
		return err
	}
	return c.SendMail(from, to, strings.NewReader("From: Me <"+from+">\r\nTo: "+strings.Join(to, ", ")+"\r\nBcc: hidden@x.example\r\nSubject: "+subject+"\r\n\r\nHi.\r\n.dot\r\n"))
}

func (d *device) outbox() []Entry { return List(d.Device.Files) }

func (d *device) one() Entry {
	d.t.Helper()
	l := d.outbox()
	if len(l) != 1 {
		d.t.Fatalf("%d messages in the outbox", len(l))
	}
	return l[0]
}

func (d *device) inbox() []string {
	d.t.Helper()
	ok(d.t, d.Sync.Sync())
	var out []string
	for _, r := range d.Device.Files.List(mail.Root + "/state") {
		b, _, err := d.Device.Files.Read(r.Path)
		if err != nil {
			continue
		}
		_, h, _ := strings.Cut(string(b), `"message": "`)
		b, _, _ = d.Device.Files.Read(mail.Root + "/messages/" + h[:2] + "/" + h[:64] + ".eml")
		out = append(out, string(b))
	}
	return out
}

func until(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !f(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("did not happen: " + what)
		}
	}
}

func (p *provider) wait(t *testing.T, want ...string) {
	t.Helper()
	until(t, fmt.Sprint("provider has ", want), func() bool { return len(p.list()) >= len(want) })
	if got := p.list(); !slices.Equal(got, want) {
		t.Fatalf("provider got %q, want %q", got, want)
	}
}

func TestRightProvider(t *testing.T) {
	server, client := certificate(t)
	home, work, plain := newProvider(t, "tls", server), newProvider(t, "starttls", server), newProvider(t, "none", nil)
	d := newDevice(t, 1, client)
	d.account("home", home, "tls", nil, "ann@home.example")
	d.account("work", work, "starttls", nil, "ann@work.example")
	d.account("local", plain, "none", func(a *account.Account) { a.Send.Unsigned = true }, "*@local.example")
	ok(t, d.submit("ann@home.example", "a", "x@x.example", "y@x.example"))
	ok(t, d.submit("ann+shop@work.example", "b", "x@x.example"))
	ok(t, d.submit("any@local.example", "c", "x@x.example"))
	home.wait(t, "x@x.example: a", "y@x.example: a")
	work.wait(t, "x@x.example: b")
	plain.wait(t, "x@x.example: c")

	if by, _, err := sign.Check([]byte(home.last)); err != nil || by != d.id {
		t.Error("signature:", by, err)
	}
	if _, _, err := sign.Check([]byte(plain.last)); !errors.Is(err, sign.ErrNone) {
		t.Error("signed although switched off", err)
	}
	for _, p := range []*provider{home, plain} {
		if strings.Contains(p.last, "Bcc") || strings.Contains(p.last, "hidden") || !strings.Contains(p.last, "\r\nMessage-ID: <") ||
			!strings.Contains(p.last, "\r\nDate: ") || !strings.HasSuffix(p.last, "\r\n\r\nHi.\r\n.dot\r\n") {
			t.Errorf("message is\n%s", p.last)
		}
	}
	until(t, "outbox empty", func() bool { return d.Count("outbox") == 0 })
	if n := len(d.inbox()); n != 0 {
		t.Errorf("%d notices", n)
	}
}

func TestOnlyWithPassword(t *testing.T) {
	d := newDevice(t, 1, nil)
	c, err := smtp.Dial(d.addr)
	ok(t, err)
	defer c.Close()
	if err := c.Mail("a@b.example", nil); err == nil {
		t.Error("accepted without a password")
	}
	if err := c.Auth(sasl.NewPlainClient("", "me", "wrong")); err == nil {
		t.Error("wrong password accepted")
	}
}

func TestAskAndAnswerElsewhere(t *testing.T) {
	p, q := newProvider(t, "none", nil), newProvider(t, "none", nil)
	a, b := newDevice(t, 1, nil), newDevice(t, 2, nil)
	a.account("home", p, "none", nil, "ann@home.example")
	a.account("work", q, "none", nil, "ann@work.example")
	ok(t, a.submit("info@work.example", "hello", "x@x.example"))
	until(t, "asked", func() bool { return len(a.inbox()) == 1 })
	if s := a.inbox()[0]; !strings.Contains(s, "personalsync mail send "+a.one().ID+" work\r\n") || strings.Contains(s, " home\r\n") {
		t.Errorf("notice:\n%s", s)
	}
	time.Sleep(200 * time.Millisecond)
	if len(p.list())+len(q.list()) > 0 {
		t.Fatal("sent without asking")
	}
	// The other device has the question as well, and answers.
	b.Pull(a.Device)
	if len(b.inbox()) != 1 {
		t.Error("the other device does not ask")
	}
	accounts, err := account.Load(b.self)
	ok(t, err)
	i := slices.IndexFunc(accounts, func(a account.Account) bool { return a.Name == "home" })
	b.outside(func(fs disk.FS) error { return Choose(fs, b.one(), accounts[i]) })
	time.Sleep(200 * time.Millisecond)
	if len(p.list()) > 0 {
		t.Fatal("sent by the wrong device")
	}
	a.Pull(b.Device)
	p.wait(t, "x@x.example: hello")
	until(t, "outbox and notice gone", func() bool { return a.Count("outbox") == 0 && len(a.inbox()) == 0 })
	b.Pull(a.Device)
	if b.Count("outbox") != 0 || len(b.inbox()) != 0 {
		t.Error("left over on the other device")
	}

	ok(t, a.submit("me@personalsync", "oops", "x@x.example"))
	until(t, "asked", func() bool { return len(a.inbox()) == 1 })
	a.outside(func(fs disk.FS) error { return Drop(fs, a.one()) })
	until(t, "dropped", func() bool { return a.Count("outbox") == 0 && len(a.inbox()) == 0 })

	// Learning the address is an answer too.
	ok(t, a.submit("new@new.example", "learnt", "x@x.example"))
	until(t, "asked", func() bool { return len(a.inbox()) == 1 })
	a.account("work", q, "none", nil, "ann@work.example", "new@new.example")
	q.wait(t, "x@x.example: learnt")
}

// Mail for an account leaves from one device only.
func TestAlwaysFromOneDevice(t *testing.T) {
	p := newProvider(t, "none", nil)
	laptop, desktop := newDevice(t, 1, nil), newDevice(t, 2, nil)
	via := func(a *account.Account) { a.Send.Device = desktop.id }
	laptop.account("home", p, "none", via, "ann@home.example")
	ok(t, laptop.submit("ann@home.example", "one", "x@x.example"))
	time.Sleep(400 * time.Millisecond)
	if len(p.list()) > 0 {
		t.Fatal("the laptop sent it")
	}
	desktop.Pull(laptop.Device)
	p.wait(t, "x@x.example: one")
	if by, _, err := sign.Check([]byte(p.last)); err != nil || by != laptop.id {
		t.Error("must be signed where it was written", by, err)
	}
	until(t, "done", func() bool { return desktop.Count("outbox") == 0 })
	laptop.Pull(desktop.Device)
	if laptop.Count("outbox") != 0 {
		t.Error("still in the laptop's outbox")
	}

	// The desktop learns first that it should send. The laptop does not know,
	// and sends by itself. The desktop must not send it too.
	laptop.account("home", p, "none", nil, "ann@home.example")
	desktop.Pull(laptop.Device)
	desktop.account("home", p, "none", via, "ann@home.example")
	laptop.stop() // caught just before sending
	ok(t, laptop.submit("ann@home.example", "two", "x@x.example"))
	desktop.Pull(laptop.Device)
	time.Sleep(300 * time.Millisecond)
	if len(p.list()) != 1 {
		t.Fatal("the desktop sent what it was not given")
	}
	laptop.start()
	p.wait(t, "x@x.example: one", "x@x.example: two")
	desktop.Pull(laptop.Device)
	laptop.Pull(desktop.Device)
	time.Sleep(300 * time.Millisecond)
	p.wait(t, "x@x.example: one", "x@x.example: two")
}

func TestTrouble(t *testing.T) {
	p := newProvider(t, "none", nil)
	d := newDevice(t, 1, nil)
	d.account("home", p, "none", nil, "ann@home.example")

	// Each recipient gets it exactly once, whatever happens with the others.
	ok(t, d.submit("ann@home.example", "mixed", "a@x.example", "later@x.example", "nobody@x.example"))
	p.wait(t, "a@x.example: mixed")
	time.Sleep(400 * time.Millisecond)
	p.wait(t, "a@x.example: mixed")
	p.mu.Lock()
	p.open = true
	p.mu.Unlock()
	p.wait(t, "a@x.example: mixed", "later@x.example: mixed")
	until(t, "told about the refused one", func() bool {
		l := d.inbox()
		return len(l) == 1 && strings.Contains(l[0], "nobody@x.example") && strings.Contains(l[0], "unknown user") && !strings.Contains(l[0], "To: a@x")
	})
	if to := d.one().Status.To; !slices.Equal(to, []string{"nobody@x.example"}) {
		t.Error("left", to)
	}
	n := d.one().Status.Tries
	time.Sleep(400 * time.Millisecond)
	if d.one().Status.Tries != n {
		t.Error("tried again without being asked")
	}
	accounts, _ := account.Load(d.self)
	d.outside(func(fs disk.FS) error { return Choose(fs, d.one(), accounts[0]) })
	until(t, "tried again when asked", func() bool { return d.one().Status.Tries == n+1 && len(d.inbox()) == 2 })
	d.outside(func(fs disk.FS) error { return Drop(fs, d.one()) })
	until(t, "all gone", func() bool { return d.Count("outbox") == 0 && len(d.inbox()) == 0 })

	// A wrong password, then the right one.
	d.account("home", p, "none", func(a *account.Account) { a.Password = "old" }, "ann@home.example")
	d.Sender.mu.Lock()
	d.Sender.Pause = func(int) time.Duration { return time.Hour }
	d.Sender.mu.Unlock()
	ok(t, d.submit("ann@home.example", "after", "a@x.example"))
	until(t, "told", func() bool { l := d.inbox(); return len(l) == 1 && strings.Contains(l[0], "login refused") })
	tries := d.one().Status.Tries
	d.Sender.Again() // as after sleep; but not with a wrong password, which can lock an account
	time.Sleep(300 * time.Millisecond)
	if n := d.one().Status.Tries; n != tries {
		t.Error("tried a wrong password again")
	}
	d.account("home", p, "none", nil, "ann@home.example")
	p.wait(t, "a@x.example: after", "a@x.example: mixed", "later@x.example: mixed")

	p.mu.Lock()
	p.open = false
	p.mu.Unlock()
	ok(t, d.submit("ann@home.example", "sleep", "later@x.example"))
	until(t, "waits an hour", func() bool { return d.Count("outbox") > 0 && d.one().Status.Tries == 1 })
	p.mu.Lock()
	p.open = true
	p.mu.Unlock()
	until(t, "sent after sleep", func() bool { d.Sender.Again(); return d.Count("outbox") == 0 })

	if err := d.submit("ann@home.example", "x", "nodomain"); err == nil {
		t.Error("bad recipient accepted")
	}
	if _, err := d.Add("a@b.example", []string{"x@x.example"}, []byte("Subject: no sender\r\n\r\n")); err == nil {
		t.Error("message without From accepted")
	}
}

// The user lets the laptop send what the desktop should, as that is off.
func TestTakeOver(t *testing.T) {
	p := newProvider(t, "none", nil)
	laptop, desktop := newDevice(t, 1, nil), newDevice(t, 2, nil)
	laptop.account("home", p, "none", func(a *account.Account) { a.Send.Device = desktop.id }, "ann@home.example")
	ok(t, laptop.submit("ann@home.example", "one", "x@x.example"))
	until(t, "a route", func() bool { return laptop.one().Route.Device == desktop.id })
	e := laptop.one()
	desktop.stop()
	desktop.Settle = time.Second
	// As if written long ago.
	e.Created = time.Now().Add(-2 * tellAfter)
	_, err := laptop.Device.Files.Write(Outbox+"/"+e.ID+".json", encode(e.Item), nil)
	ok(t, err)
	desktop.Pull(laptop.Device)
	desktop.start() // knows of the message, but not of the decision
	time.Sleep(300 * time.Millisecond)
	if len(p.list()) > 0 {
		t.Fatal("did not wait for what the others say")
	}
	laptop.outside(func(d disk.FS) error { return Take(d, e, account.Account{Name: "home"}, laptop.id) })
	p.wait(t, "x@x.example: one")
	until(t, "done", func() bool { return laptop.Count("outbox") == 0 })
	desktop.Pull(laptop.Device)
	time.Sleep(1200 * time.Millisecond)
	p.wait(t, "x@x.example: one")

	// Without a decision it does send, after the wait.
	desktop.stop()
	ok(t, laptop.submit("ann@home.example", "two", "x@x.example"))
	until(t, "a route", func() bool { return laptop.one().Route.Device == desktop.id })
	e = laptop.one()
	e.Created = time.Now().Add(-2 * tellAfter)
	_, err = laptop.Device.Files.Write(Outbox+"/"+e.ID+".json", encode(e.Item), nil)
	ok(t, err)
	desktop.Pull(laptop.Device)
	desktop.start()
	p.wait(t, "x@x.example: one", "x@x.example: two")
}

// Only the desktop has the password.
func TestHolder(t *testing.T) {
	p := newProvider(t, "none", nil)
	laptop, desktop := newDevice(t, 1, nil), newDevice(t, 2, nil)
	desktop.stop()
	desktop.Password = func(name string) (string, error) { return "secret", nil }
	desktop.start()
	x := account.Account{Name: "home", User: "home", Send: account.Send{Server: p.addr, Security: "none"}, Addresses: []string{"ann@home.example"}, Holder: desktop.id}
	laptop.outside(func(d disk.FS) error { return account.Save(d, x, "") })
	ok(t, laptop.submit("ann@home.example", "one", "x@x.example"))
	until(t, "a route", func() bool { return laptop.one().Route.Device == desktop.id })
	time.Sleep(200 * time.Millisecond)
	if len(p.list()) > 0 {
		t.Fatal("the laptop sent it")
	}
	desktop.Pull(laptop.Device)
	p.wait(t, "x@x.example: one")
	until(t, "done", func() bool { return desktop.Count("outbox") == 0 })
	laptop.Pull(desktop.Device)

	// The user had chosen the laptop, and it lost the password then.
	e := Entry{Item: Item{From: "ann@home.example", Device: laptop.id, To: []string{"x@x.example"}}, Answer: Answer{Route: Route{Account: "home", Device: laptop.id}}}
	e.Status.To = e.To
	if q := e.Plan([]account.Account{x}, nil); q.Ask == "" || len(q.Likely) != 1 {
		t.Error("nobody can send it, and the user is not asked", q)
	}
	e.Answer, e.Route = Answer{}, Route{Account: "home", Device: laptop.id}
	if q := e.Plan([]account.Account{x}, nil); q.Ask != "" {
		t.Error("the laptop can still change that itself", q.Ask)
	}
}

func TestTidy(t *testing.T) {
	d := newDevice(t, 1, nil)
	put := func(name string) {
		t.Helper()
		_, err := d.Device.Files.Write(Outbox+"/"+name, []byte("x"), nil)
		ok(t, err)
	}
	d.stop()
	put("half.json") // removing it was interrupted
	put("half.eml")
	put("half.route")
	ok(t, d.Device.Files.Remove(Outbox+"/half.json", nil))
	put("new.eml") // the .json may be about to follow
	d.start()
	until(t, "tidied", func() bool { return d.Count("outbox") == 1 })
	time.Sleep(200 * time.Millisecond)
	if _, there := d.Device.Files.Stat(Outbox + "/new.eml"); !there {
		t.Error("removed a message that was being added")
	}
}

// A device that was to send mail and is removed must not keep it.
func TestRemovedDevice(t *testing.T) {
	p := newProvider(t, "none", nil)
	laptop, phone, desktop := newDevice(t, 1, nil), newDevice(t, 2, nil), newDevice(t, 3, nil)
	desktop.stop()
	var gone atomic.Pointer[[]identity.ID]
	gone.Store(&[]identity.ID{})
	for _, d := range []*device{laptop, phone} {
		d.stop()
		d.Gone = func(id identity.ID) bool { return slices.Contains(*gone.Load(), id) }
		d.Devices = func() []identity.ID { return []identity.ID{laptop.id, phone.id} }
		d.start()
	}
	laptop.account("home", p, "none", func(a *account.Account) { a.Send.Device = desktop.id }, "ann@home.example")
	ok(t, laptop.submit("ann@home.example", "waiting", "x@x.example"))
	phone.Pull(laptop.Device)
	time.Sleep(300 * time.Millisecond)
	if len(p.list()) != 0 {
		t.Fatal("sent by another device")
	}
	gone.Store(&[]identity.ID{desktop.id})
	laptop.kick <- struct{}{}
	phone.kick <- struct{}{}
	p.wait(t, "x@x.example: waiting")
	ok(t, laptop.submit("ann@home.example", "later", "x@x.example"))
	p.wait(t, "x@x.example: later", "x@x.example: waiting")
	until(t, "empty outbox", func() bool { return laptop.Count("outbox") == 0 })
	phone.Pull(laptop.Device)
	time.Sleep(300 * time.Millisecond)
	p.wait(t, "x@x.example: later", "x@x.example: waiting")

	// If the one that wrote it is gone too, one other does it, after a while.
	e := Entry{Item: Item{Device: desktop.id, Created: time.Now()}}
	if laptop.heir(e) || phone.heir(e) {
		t.Error("too early")
	}
	e.Created = time.Now().Add(-2 * tellAfter)
	if laptop.heir(e) == phone.heir(e) {
		t.Error("not exactly one")
	}
}

func TestSignatureSurvivesConversion(t *testing.T) {
	p := newProvider(t, "none", nil)
	d := newDevice(t, 1, nil)
	d.account("home", p, "none", nil, "ann@home.example")
	c, err := smtp.Dial(d.addr)
	ok(t, err)
	defer c.Close()
	ok(t, c.Auth(sasl.NewPlainClient("", "me", "local password")))
	ok(t, c.SendMail("ann@home.example", []string{"x@x.example"}, strings.NewReader("From: ann@home.example\r\nSubject: x\r\n"+
		"Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\nGrüße\r\n")))
	p.wait(t, "x@x.example: x")
	p.mu.Lock()
	defer p.mu.Unlock()
	if !strings.Contains(p.last, "Gr=C3=BC=C3=9Fe") {
		t.Error(p.last)
	}
	if by, _, err := sign.Check([]byte(p.last)); err != nil || by != d.id {
		t.Error(by, err)
	}
}

// What changes while other mail is being sent counts for the rest.
func TestChangedMeanwhile(t *testing.T) {
	p := newProvider(t, "none", nil)
	p.hold = make(chan struct{})
	d := newDevice(t, 1, nil)
	ok(t, d.submit("me@x.example", "first", "slow@y.example"))
	ok(t, d.submit("me@x.example", "second", "ann@y.example"))
	ok(t, d.submit("me@x.example", "third", "ann@y.example"))
	d.account("x", p, "none", nil, "me@x.example")
	until(t, "sending", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.busy["x"] })
	l := d.outbox()
	if len(l) != 3 || l[1].Subject != "second" {
		t.Fatal(l)
	}
	d.outside(func(f disk.FS) error { return Drop(f, l[1]) })
	close(p.hold)
	until(t, "empty outbox", func() bool { return len(d.outbox()) == 0 })
	p.wait(t, "ann@y.example: third", "slow@y.example: first")
}

// A friend's device that took a message meanwhile does not get it again.
func TestTakenMeanwhile(t *testing.T) {
	patience = 0
	p := newProvider(t, "none", nil)
	p.hold = make(chan struct{})
	d := newDevice(t, 1, nil)
	d.stop()
	t.Cleanup(func() { patience = 10 * time.Minute })
	d.Friend = func(address string) (ToFriend, bool) { return ToFriend{Person: "ben"}, address == "ben@y.example" }
	d.Rule = func(string) string { return Direct }
	d.start()
	ok(t, d.submit("me@x.example", "first", "slow@y.example"))
	ok(t, d.submit("me@x.example", "second", "ben@y.example", "ann@y.example"))
	d.account("x", p, "none", nil, "me@x.example")
	until(t, "sending", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.busy["x"] })
	ok(t, Got(d.Device.Files, d.outbox()[1].Item, "ben"))
	close(p.hold)
	until(t, "empty outbox", func() bool { return len(d.outbox()) == 0 })
	p.wait(t, "ann@y.example: second", "slow@y.example: first")
}

func TestHiddenRecipients(t *testing.T) {
	d := newDevice(t, 1, nil)
	it, err := d.Add("", []string{"ann@y.example"}, []byte("From: me@x.example\r\nResent-Bcc: secret@y.example\r\nBcc: secret@y.example\r\n\r\nHi\r\n"))
	ok(t, err)
	b, _, err := d.Device.Files.Read(Outbox + "/" + it.ID + ".eml")
	ok(t, err)
	if strings.Contains(string(b), "secret") {
		t.Errorf("%s", b)
	}
}

// Some servers close the connection without an answer to QUIT.
func TestCheckWithoutGoodbye(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		io.WriteString(c, "220 hello\r\n")
		for in := bufio.NewScanner(c); in.Scan(); {
			switch cmd, _, _ := strings.Cut(in.Text(), " "); cmd {
			case "EHLO":
				io.WriteString(c, "250-hello\r\n250 AUTH PLAIN\r\n")
			case "AUTH":
				io.WriteString(c, "235 ok\r\n")
			default:
				return
			}
		}
	}()
	a := account.Account{Name: "x", User: "me", Password: "secret", Send: account.Send{Server: ln.Addr().String(), Security: "none"}}
	ok(t, Check(t.Context(), a, nil))
}

// A provider that cannot do it will not learn it in three days, and the others
// get their mail.
func TestAddressNotASCII(t *testing.T) {
	p := newProvider(t, "none", nil)
	d := newDevice(t, 1, nil)
	d.account("x", p, "none", nil, "me@x.example")
	_, err := d.Add("", []string{"jörg@y.example", "ann@y.example"}, []byte("From: me@x.example\r\nSubject: one\r\n\r\nHi\r\n"))
	ok(t, err)
	p.wait(t, "ann@y.example: one")
	until(t, "the user is asked", func() bool { return d.one().Status.Failed })
	if e := d.one(); !slices.Equal(e.Status.To, []string{"jörg@y.example"}) {
		t.Error(e.Status)
	}
}
