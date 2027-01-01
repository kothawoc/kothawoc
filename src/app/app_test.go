package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"personalsync/profile"
	"personalsync/remote"
	"personalsync/screen"
	"personalsync/sound"
)

type dev struct {
	*App
	t             *testing.T
	notes         chan Note
	more          func(*Options) // changes them before the start
	imap          string         // address, "" for none
	free          func() (int64, error)
	received      string        // folder for received files
	hand          remote.Device // nil if it cannot be controlled
	touch         bool
	capture       func(context.Context) (remote.Capture, error)
	record        sound.Recorder
	quiet         sound.Recorder
	play          sound.Player
	run           func(string) error
	screen        func(context.Context, remote.Tokens) (screen.Source, error)
	asks          bool // its desktop does
	seen          seen
	media         func(string, string, int) error
	watchMedia    func(context.Context, func([]Player))
	speaker       func(string, string, int) error
	watchSpeakers func(context.Context, func([]sound.Speaker))
	mirrorer      func(action, key, text string) error
	battery       func() *Battery
	ring          func(bool, string) error
	text          func(number, text string) error
	calls         func(action, number string) error
	texts         func(thread string, before int64, most int) ([]PhoneText, error)
	textArt       func(id string) ([]byte, error)
	clips         chan string // nil if it has no clipboard
	pictures      chan []byte
}

func newDev(t *testing.T, name string) *dev {
	t.Helper()
	p, err := profile.Open(t.TempDir())
	ok(t, err)
	ok(t, p.SetName(name))
	d := &dev{t: t, notes: make(chan Note, 20), received: t.TempDir(), clips: make(chan string, 20), pictures: make(chan []byte, 5)}
	d.start(p)
	t.Cleanup(func() { d.Stop() })
	return d
}

func (d *dev) start(p *profile.Profile) {
	d.t.Helper()
	var set func(string) error
	if d.clips != nil {
		set = func(s string) error { d.clips <- s; return nil }
	}
	var control func(context.Context, remote.Tokens, func() []remote.Screen) (remote.Device, error)
	if d.hand != nil {
		control = func(context.Context, remote.Tokens, func() []remote.Screen) (remote.Device, error) {
			return d.hand, nil
		}
	}
	o := Options{
		Remote: control, DesktopAsks: d.asks,
		Touch:   d.touch,
		Capture: d.capture,
		Calls:   d.calls, Text: d.text, Texts: d.texts, TextPicture: d.textArt,
		Record: d.record, RecordQuiet: d.quiet, Play: d.play,
		Screen: d.screen, Compress: func() screen.Encoder { return plain{} },
		Expand: func() (screen.Decoder, error) { return plain{}, nil }, ShowScreen: d.seen.show,
		Run: d.run, Media: d.media, WatchMedia: d.watchMedia, SetSpeaker: d.speaker, WatchSpeakers: d.watchSpeakers,
		Mirror: d.mirrorer, Battery: d.battery, Ring: d.ring,
		Inbox: d.received, SetClipboard: set, SetPicture: func(b []byte) error { d.pictures <- b; return nil },
		IMAP: d.imap, Free: d.free, LAN: true, Listen: "127.0.0.1:0", // for relink
		Notify: func(n Note) error { d.notes <- n; return nil }, Log: slog.New(slog.NewTextHandler(d.t.Output(), nil)).With("on", p.Name()),
		Networks: func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("127.0.0.1/8")} },
	}
	if d.more != nil {
		d.more(&o)
	}
	a, err := Start(p, o)
	ok(d.t, err)
	d.App = a
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (d *dev) state() State {
	d.t.Helper()
	s, err := d.State()
	ok(d.t, err)
	return s
}

func (d *dev) trusts() string {
	var l []string
	for _, x := range d.state().Devices {
		l = append(l, x.Name)
	}
	return strings.Join(l, " ")
}

func until(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !f(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("did not happen: " + what)
		}
	}
}

func (d *dev) phase(want string) PairState {
	d.t.Helper()
	until(d.t, d.Profile.Name()+" "+want, func() bool { return d.state().Pair.Phase == want })
	return d.state().Pair
}

func pair(show, read *dev) {
	show.t.Helper()
	ok(show.t, show.ShowCode(false))
	ok(show.t, read.ReadCode(show.state().Pair.Code, false))
}

func TestPairing(t *testing.T) {
	desk, phone := newDev(t, "desk"), newDev(t, "phone")
	ok(t, os.WriteFile(filepath.Join(desk.state().Folder, "note.txt"), []byte("hi"), 0o600))
	pair(desk, phone)
	if s := phone.phase("done"); s.Device != "desk" {
		t.Error(s)
	}
	if s := desk.phase("done"); s.Device != "phone" || s.Code != "" {
		t.Error(s)
	}
	until(t, "first sync, without waiting for Tor", func() bool {
		b, err := os.ReadFile(filepath.Join(phone.state().Folder, "note.txt"))
		return err == nil && string(b) == "hi"
	})
	if v := phone.state().Devices[0].Via; len(v) != 1 || v[0] != "lan" {
		t.Error(v)
	}

	// A third one: a member shows the code, and introduces it to the other.
	pi := newDev(t, "pi")
	pair(pi, phone) // the new one can also be the one that shows
	pi.phase("done")
	until(t, "introduced", func() bool { return desk.trusts() == "phone pi" && pi.trusts() == "desk phone" })

	ok(t, desk.group.Remove(phone.Profile.ID))
	until(t, "link closed", func() bool { return len(desk.node.Links()) == 0 })
	if desk.trusts() != "pi" {
		t.Error(desk.trusts())
	}
}

func TestCodeWorksOnce(t *testing.T) {
	a, b, c := newDev(t, "a"), newDev(t, "b"), newDev(t, "c")
	ok(t, a.ShowCode(false))
	code := a.state().Pair.Code
	ok(t, b.ReadCode(code, false))
	b.phase("done")
	a.phase("done")
	ok(t, c.ReadCode(code, false))
	if s := c.phase("failed"); s.Text == "" {
		t.Error("no reason")
	}
	if a.trusts() != "b" || c.trusts() != "" {
		t.Error(a.trusts(), c.trusts())
	}
	ok(t, a.ShowCode(false))
	code = a.state().Pair.Code
	a.CancelPairing()
	if s := a.state().Pair; s.Phase != "" {
		t.Error(s)
	}
	ok(t, c.ReadCode(code, false))
	c.phase("failed")
	if err := a.ReadCode(code, false); err == nil {
		t.Error("read its own code")
	}
	if err := a.ReadCode("hello", false); err == nil {
		t.Error("read nonsense")
	}

	// A wrong secret does not end pairing mode for others.
	ok(t, a.ShowCode(false))
	code = a.state().Pair.Code
	parts := strings.Split(code, ":")
	parts[3] = strings.Repeat("A", len(parts[3]))
	ok(t, c.ReadCode(strings.Join(parts, ":"), false))
	c.phase("failed")
	a.phase("show")
	ok(t, c.ReadCode(code, false))
	a.phase("done")
}

func TestJoiningGroups(t *testing.T) {
	a, a2, b, b2 := newDev(t, "a"), newDev(t, "a2"), newDev(t, "b"), newDev(t, "b2")
	pair(a, a2)
	a.phase("done")
	pair(b, b2)
	b.phase("done")

	pair(a, b)
	if s := a.phase("ask"); s.Device != "b" || s.Others != 1 {
		t.Error(s)
	}
	b.phase("ask")
	ok(t, a.AnswerPairing(true))
	ok(t, b.AnswerPairing(false))
	a.phase("failed")
	b.phase("failed")
	if a.trusts() != "a2" || b.trusts() != "b2" {
		t.Error("shared although declined")
	}
	pair(a, b)
	a.phase("ask")
	b.phase("ask")
	ok(t, a.AnswerPairing(true))
	ok(t, b.AnswerPairing(true))
	until(t, "one group", func() bool {
		return a.trusts() == "a2 b b2" && b.trusts() == "a a2 b2" && a2.trusts() == "a b b2" && b2.trusts() == "a a2 b"
	})
}

func TestControl(t *testing.T) {
	a := newDev(t, "a")
	var s State
	ok(t, Ask(a.Profile, Request{Do: "state"}, &s))
	if s.Name != "a" {
		t.Error(s)
	}
	if err := Ask(a.Profile, Request{Do: "nonsense"}, nil); err == nil || !strings.Contains(err.Error(), "nonsense") {
		t.Error(err)
	}
	if st, err := os.Stat(filepath.Join(a.Profile.Dir, controlFile)); err != nil || st.Mode().Perm() != 0o600 {
		t.Error("others can control it", err)
	}
	var out struct{ Call int }
	ok(t, json.Unmarshal(a.CallJSON([]byte(`{"call":7,"do":"mail"}`)), &out))
	if out.Call != 7 {
		t.Error(out)
	}
	p := a.Profile
	ok(t, a.Stop())
	if err := Ask(p, Request{Do: "state"}, nil); err != ErrNotRunning {
		t.Error(err)
	}
	a.start(p) // the profile can be used again in the same process
}
