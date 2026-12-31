package filesync

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/pim"
	"personalsync/store"
	"personalsync/transport/tcp"
)

type device struct {
	files *store.Store
	sync  *Service
	t     *testing.T
	id    identity.ID
	node  *link.Node
	tcp   *tcp.Transport
	dir   string
	delay time.Duration
	stop  func()
}

// start runs a device whose files are in dir. It trusts everyone.
func start(t *testing.T, seed byte, dir string) *device {
	t.Helper()
	b := make([]byte, ed25519.SeedSize)
	b[0] = seed
	signer, err := gossh.NewSignerFromKey(ed25519.NewKeyFromSeed(b))
	if err != nil {
		t.Fatal(err)
	}
	id, _ := identity.FromSSH(signer.PublicKey())
	files, err := store.Open(dir, id, store.Options{Merge: pim.Merger{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &device{files: files, t: t, id: id, dir: dir, tcp: &tcp.Transport{ListenAddr: "127.0.0.1:0"}}
	d.node = &link.Node{Signer: signer, Trusted: func(identity.ID) bool { return true }, Services: map[string]link.Handler{}}
	s := &Service{Node: d.node, Store: files, Retry: 20 * time.Millisecond}
	s.Register()
	d.sync = s
	d.node.OnLink = func(l *link.Link) { s.OnLink(ctx, l) }
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	stopped := false
	d.stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		for _, l := range d.node.Links() {
			l.Close()
		}
		<-done
		files.Close()
	}
	t.Cleanup(d.stop)
	return d
}

func (d *device) connect(to *device) *link.Link {
	d.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	d.t.Cleanup(cancel)
	ln, err := to.tcp.Listen(ctx)
	if err != nil {
		d.t.Fatal(err)
	}
	go to.node.ServeOne("tcp", ln, d.id, 5*time.Second)
	d.t.Cleanup(func() { ln.Close() })
	d.tcp.SetAddr(to.id, ln.Addr().String())
	l, err := d.node.Connect(ctx, slow{d.tcp, d.delay}, to.id)
	if err != nil {
		d.t.Fatal(err)
	}
	return l
}

func (d *device) write(p, s string) {
	d.t.Helper()
	f := filepath.Join(d.dir, "self", p)
	os.MkdirAll(filepath.Dir(f), 0o700)
	if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
		d.t.Fatal(err)
	}
}

func (d *device) tree() map[string]string {
	out := map[string]string{}
	top := filepath.Join(d.dir, "self")
	filepath.WalkDir(top, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil // changing under us
		}
		if e.Name() == ".sync" {
			return fs.SkipDir
		}
		if !e.IsDir() {
			b, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(top, p)
			out[rel] = string(b)
		}
		return nil
	})
	return out
}

func waitSame(t *testing.T, want map[string]string, ds ...*device) {
	t.Helper()
	end := time.Now().Add(15 * time.Second)
	for {
		ok := true
		for _, d := range ds {
			ok = ok && maps.Equal(d.tree(), want)
		}
		if ok {
			return
		}
		if time.Now().After(end) {
			for i, d := range ds {
				got := d.tree()
				t.Logf("device %d has %d files, want %d", i, len(got), len(want))
			}
			t.Fatal("devices did not become the same")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The first and last devices are never linked to each other.
func TestThreeInALine(t *testing.T) {
	a, b, c := start(t, 1, t.TempDir()), start(t, 2, t.TempDir()), start(t, 3, t.TempDir())
	want := map[string]string{}
	for i := range 300 {
		p := fmt.Sprintf("contacts/%d.vcf", i)
		want[p] = fmt.Sprint("contact ", i)
		a.write(p, want[p])
	}
	c.write("from-c", "c")
	want["from-c"] = "c"
	a.connect(b)
	b.connect(c)
	waitSame(t, want, a, b, c)

	// While linked, changes arrive by themselves.
	a.write("contacts/5.vcf", "edited")
	want["contacts/5.vcf"] = "edited"
	os.Remove(filepath.Join(c.dir, "self", "contacts/6.vcf"))
	delete(want, "contacts/6.vcf")
	waitSame(t, want, a, b, c)
}

func TestOfflineThenBack(t *testing.T) {
	dir := t.TempDir()
	a, b := start(t, 1, t.TempDir()), start(t, 2, dir)
	a.write("n", "1")
	a.write("gone", "x")
	a.connect(b)
	waitSame(t, map[string]string{"n": "1", "gone": "x"}, a, b)
	b.stop()
	a.write("n", "2")
	os.Remove(filepath.Join(a.dir, "self", "gone"))
	os.WriteFile(filepath.Join(dir, "self", "new"), []byte("made while stopped"), 0o600)
	b = start(t, 2, dir)
	a.connect(b)
	waitSame(t, map[string]string{"n": "2", "new": "made while stopped"}, a, b)
}

func TestLinkBreaksDuringSync(t *testing.T) {
	a, b := start(t, 1, t.TempDir()), start(t, 2, t.TempDir())
	want := map[string]string{}
	rng := rand.New(rand.NewPCG(1, 1))
	for i := range 40 {
		p := fmt.Sprintf("big/%d", i)
		data := make([]byte, 512<<10)
		for j := range data {
			data[j] = byte(rng.Uint32())
		}
		want[p] = string(data)
		a.write(p, want[p])
	}
	for range 6 {
		l := a.connect(b)
		time.Sleep(60 * time.Millisecond)
		l.Close()
		// Whatever has arrived must be whole.
		for p, s := range b.tree() {
			if s != want[p] {
				t.Fatalf("%s is incomplete: %d bytes", p, len(s))
			}
		}
	}
	a.connect(b)
	waitSame(t, want, a, b)
}

// A file that changes while it is being sent must end up right.
func TestFileKeepsChanging(t *testing.T) {
	a, b := start(t, 1, t.TempDir()), start(t, 2, t.TempDir())
	a.connect(b)
	var last string
	for i := range 40 {
		last = strings.Repeat(fmt.Sprint(i, " "), 20000)
		a.write("log", last)
		time.Sleep(20 * time.Millisecond)
	}
	waitSame(t, map[string]string{"log": last}, a, b)
}

func TestUnreadableFileDoesNotStopOthers(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read everything")
	}
	a, b := start(t, 1, t.TempDir()), start(t, 2, t.TempDir())
	a.write("locked", "secret")
	a.write("n", "x")
	a.connect(b)
	waitSame(t, map[string]string{"locked": "secret", "n": "x"}, a, b)
	f := filepath.Join(a.dir, "self", "locked")
	os.WriteFile(f, []byte("changed"), 0o600)
	os.Chmod(f, 0)
	a.write("m", "y")
	waitSame(t, map[string]string{"locked": "secret", "n": "x", "m": "y"}, b)
	os.Chmod(f, 0o600)
	waitSame(t, map[string]string{"locked": "changed", "n": "x", "m": "y"}, a, b)
}

func TestEmptyAndLargeFiles(t *testing.T) {
	a, b := start(t, 1, t.TempDir()), start(t, 2, t.TempDir())
	big := string(bytes.Repeat([]byte("0123456789abcdef"), 2<<20)) // 32 MiB
	a.write("empty", "")
	a.write("big", big)
	a.connect(b)
	waitSame(t, map[string]string{"empty": "", "big": big}, a, b)
}

// slow delays everything in both directions, like Tor.
type slow struct {
	*tcp.Transport
	delay time.Duration
}

func (s slow) Dial(ctx context.Context, p identity.ID) (net.Conn, error) {
	c, err := s.Transport.Dial(ctx, p)
	if err != nil || s.delay == 0 {
		return c, err
	}
	near, far := net.Pipe()
	carry := func(dst, src net.Conn) {
		type chunk struct {
			b  []byte
			at time.Time
		}
		q := make(chan chunk, 4096)
		go func() {
			defer close(q)
			for {
				b := make([]byte, 32<<10)
				n, err := src.Read(b)
				if err != nil {
					return
				}
				q <- chunk{b[:n], time.Now().Add(s.delay)}
			}
		}()
		for c := range q {
			time.Sleep(time.Until(c.at))
			dst.Write(c.b)
		}
		dst.Close()
	}
	go carry(c, far)
	go carry(far, c)
	return near, nil
}

// On a slow link many files must be fetched at once, even when they are
// noticed one by one.
func TestManyFilesOnSlowLink(t *testing.T) {
	a, b := start(t, 1, t.TempDir()), start(t, 2, t.TempDir())
	b.delay = 150 * time.Millisecond
	b.connect(a)
	want := map[string]string{}
	begin := time.Now()
	for i := range 200 {
		p := fmt.Sprintf("m/%d", i)
		want[p] = fmt.Sprint(i)
		a.write(p, want[p])
	}
	waitSame(t, want, a, b)
	// One at a time would take 200 x 300ms = a minute.
	if took := time.Since(begin); took > 8*time.Second {
		t.Errorf("took %v", took)
	} else {
		t.Logf("took %v", took)
	}
}

// Two devices change different details of one event while apart.
func TestSeparateEditsToOneEventMerge(t *testing.T) {
	ev := func(lines string) string {
		return "BEGIN:VCALENDAR\r\nPRODID:x\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nDTSTAMP:20260101T000000Z\r\nUID:1\r\n" + lines + "END:VEVENT\r\nEND:VCALENDAR\r\n"
	}
	const p = "calendars/personal/1.ics"
	a, b := start(t, 1, t.TempDir()), start(t, 2, t.TempDir())
	a.write(p, ev("SUMMARY:s\r\n"))
	l := a.connect(b)
	// Recorded, not just there: until then an edit cannot be merged.
	settled(t, func() bool { _, ok := b.files.Stat(p); return ok })
	l.Close()
	a.write(p, ev("LOCATION:here\r\nSUMMARY:s\r\n"))
	b.write(p, ev("SUMMARY:new\r\n"))
	time.Sleep(time.Second) // let both notice while apart
	a.connect(b)
	settled(t, func() bool { return a.tree()[p] == b.tree()[p] && strings.Contains(a.tree()[p], "LOCATION") })
	for _, d := range []*device{a, b} {
		if got := d.tree(); len(got) != 1 || !strings.Contains(got[p], "SUMMARY:new\r\n") || !strings.Contains(got[p], "LOCATION:here\r\n") {
			t.Errorf("got %q", got)
		}
	}
}

func settled(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("did not settle")
		}
	}
}

// A file that cannot be stored is tried again, without waiting for a change or
// another link.
func TestFailedFileIsTriedAgain(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write everywhere")
	}
	a, b := start(t, 1, t.TempDir()), start(t, 2, t.TempDir())
	a.write("d/one", "1")
	a.connect(b)
	waitSame(t, map[string]string{"d/one": "1"}, a, b)
	d := filepath.Join(b.dir, "self", "d")
	os.Chmod(d, 0o500)
	defer os.Chmod(d, 0o700)
	a.write("d/two", "2")
	time.Sleep(500 * time.Millisecond) // for it to fail
	os.Chmod(d, 0o700)
	waitSame(t, map[string]string{"d/one": "1", "d/two": "2"}, a, b)
}

// A large file must get there in the end over a link that never lasts long
// enough for all of it.
func TestLargeFileOverBreakingLinks(t *testing.T) {
	a, b := start(t, 1, t.TempDir()), start(t, 2, t.TempDir())
	big := make([]byte, 64<<20)
	for i := range big {
		big[i] = byte(i * i >> 7)
	}
	a.write("big", string(big))
	tmp := filepath.Join(b.dir, "self", ".sync", "tmp")
	size := func() (n int64) {
		list, _ := os.ReadDir(tmp)
		for _, e := range list {
			if i, err := e.Info(); err == nil {
				n += i.Size()
			}
		}
		return n
	}
	whole := map[string]string{"big": string(big)}
	breaks := 0
	for last := int64(0); !maps.Equal(b.tree(), whole); breaks++ {
		if breaks == 20 {
			t.Fatal("no end")
		}
		l := a.connect(b)
		settled(t, func() bool { return size() > last+8<<20 || len(b.tree()) == 1 })
		l.Close()
		settled(t, func() bool { return len(b.node.Links()) == 0 })
		last = size()
	}
	if breaks < 4 {
		t.Errorf("only %d breaks", breaks)
	}
}
