package app

import (
	"context"
	"encoding/binary"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"personalsync/direct"
	"personalsync/remote"
	"personalsync/screen"
)

// plain does not compress: a picture is its size and the first point.
type plain struct{}

func (plain) Encode(p screen.Picture, key, still bool) ([]byte, bool, error) {
	b := binary.BigEndian.AppendUint32(nil, uint32(p.W))
	b = binary.BigEndian.AppendUint32(b, uint32(p.H))
	return append(b, p.Pix[:4]...), true, nil
}
func (plain) Rate(int)    {}
func (plain) Sharp() bool { return true }
func (plain) Close()      {}
func (plain) Decode(b []byte) (screen.Picture, error) {
	p := screen.Picture{W: int(binary.BigEndian.Uint32(b)), H: int(binary.BigEndian.Uint32(b[4:]))}
	p.Pix = b[8:]
	return p, nil
}

// wall is a screen that changes all the time.
type wall struct {
	n    byte
	done chan struct{}
}

func (w *wall) Grab() (screen.Picture, bool, error) {
	w.n++
	return screen.Picture{W: 1, H: 1, Stride: 4, Pix: []byte{w.n, 1, 2, 3}}, true, nil
}
func (w *wall) Done() <-chan struct{} { return w.done }
func (w *wall) Close() error          { return nil }

func openWall(context.Context, remote.Tokens) (screen.Source, error) {
	return &wall{done: make(chan struct{})}, nil
}

// countedWall counts how often one is closed.
type countedWall struct {
	wall
	closed *atomic.Int32
}

func (w *countedWall) Close() error { w.closed.Add(1); return nil }

type seen struct {
	mu sync.Mutex
	n  int
}

func (s *seen) show(screen.Picture) { s.mu.Lock(); s.n++; s.mu.Unlock() }
func (s *seen) count() int          { s.mu.Lock(); defer s.mu.Unlock(); return s.n }

func (d *dev) sees2(t *testing.T) {
	t.Helper()
	n := d.seen.count()
	until(t, "pictures come", func() bool { return d.seen.count() > n+3 })
}

func (d *dev) withScreen() {
	d.t.Helper()
	p := d.Profile
	ok(d.t, d.Stop())
	d.screen = openWall
	d.start(p)
}

func TestScreenOfOwnDevice(t *testing.T) {
	a, b := linked(t)
	if err := a.Watch(b.id()); err == nil || !strings.Contains(err.Error(), "no screen") {
		t.Error(err)
	}
	b.withScreen()
	until(t, "gone", func() bool { return len(a.node.Links()) == 0 })
	relink(a, b)
	until(t, "known", func() bool { return a.state().Devices[0].HasScreen && !b.state().Devices[0].HasScreen })
	// Without a lasting permission, somebody has to agree.
	over := make(chan error, 1)
	go func() { over <- a.Watch(b.id()) }()
	until(t, "asked", func() bool { l := b.state().ScreenAsks; return len(l) == 1 && l[0].Name == "a" && !l[0].Friend })
	b.call(Request{Do: "screen.answer", ID: a.id()})
	if err := <-over; err == nil || !strings.Contains(err.Error(), "not allowed") || a.seen.count() != 0 {
		t.Error(err)
	}
	if s := b.state(); len(s.ScreenAsks) != 0 || len(s.Watchers) != 0 {
		t.Error("still there")
	}
	// The one who asks gives up.
	go func() { over <- a.Watch(b.id()) }()
	until(t, "asked again", func() bool { return len(b.state().ScreenAsks) == 1 })
	a.call(Request{Do: "screen.end"})
	<-over
	until(t, "question is gone", func() bool { return len(b.state().ScreenAsks) == 0 })

	b.call(Request{Do: "screen.allow", ID: a.id(), Yes: true})
	a.call(Request{Do: "screen.watch", ID: b.id()})
	a.sees2(t)
	if s := b.state(); len(s.Watchers) != 1 || s.Watchers[0].Name != "a" || !s.Devices[0].MayScreen {
		t.Errorf("%+v", s.Watchers)
	}
	if w := a.state().Watching; w == nil || w.Name != "b" {
		t.Error(w)
	}
	// It goes on when the link is replaced.
	for _, l := range a.node.Links() {
		l.Close()
	}
	until(t, "lost", func() bool { return len(b.state().Watchers) == 0 })
	relink(a, b)
	a.sees2(t)
	// Stopped there, it does not come back by itself, even if it is allowed.
	b.call(Request{Do: "screen.stop"})
	until(t, "ended", func() bool { return a.state().Watching == nil && len(b.state().Watchers) == 0 })
	a.call(Request{Do: "screen.watch", ID: b.id()})
	a.sees2(t)
	b.call(Request{Do: "screen.allow", ID: a.id()})
	until(t, "taken back", func() bool { return a.state().Watching == nil })
}

func TestScreenOfFriend(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	anna.withScreen()
	befriended(t, anna, ben)
	if err := ben.Watch(anna.id()); err == nil || !strings.Contains(err.Error(), "not allowed there") {
		t.Error(err)
	}
	if len(anna.state().ScreenAsks) != 0 {
		t.Error("asked without leave")
	}
	if _, err := anna.Call(Request{Do: "screen.allow", ID: ben.id(), Yes: true}); err == nil {
		t.Error("a friend has a lasting permission")
	}
	anna.call(Request{Do: "person.screen", ID: ben.me().String(), Yes: true})
	watch := func(yes bool) error {
		over := make(chan error, 1)
		go func() { over <- ben.Watch(anna.id()) }()
		until(t, "asked", func() bool { l := anna.state().ScreenAsks; return len(l) == 1 && l[0].Name == "Ben" && l[0].Friend })
		if ben.seen.count() != 0 && !yes {
			t.Error("seen before the answer")
		}
		anna.call(Request{Do: "screen.answer", ID: ben.id(), Yes: yes})
		return <-over
	}
	if watch(false) == nil {
		t.Error("no was not taken")
	}
	ok(t, watch(true))
	ben.sees2(t)
	// Ben ends it. The next time, Anna is asked again.
	ben.call(Request{Do: "screen.end", ID: anna.id()})
	until(t, "ended", func() bool { return len(anna.state().Watchers) == 0 })
	ok(t, watch(true))
	ben.sees2(t)
	anna.call(Request{Do: "person.screen", ID: ben.me().String()})
	until(t, "ended by Anna", func() bool { return ben.state().Watching == nil && len(anna.state().Watchers) == 0 })
	// "again" without having been allowed.
	l := ben.node.Friends()[0]
	anna.call(Request{Do: "person.screen", ID: ben.me().String(), Yes: true})
	ch, err := l.Open(screenService, []byte(`{"do":"again"}`))
	ok(t, err)
	if b := make([]byte, 1); true {
		if _, err := ch.Read(b); err != nil || b[0] == 0 {
			t.Error("went on without being asked", err)
		}
	}
}

func TestHandsOnScreen(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	k := &desk{done: make(chan struct{})}
	anna.hand = k
	anna.withScreen()
	befriended(t, anna, ben)
	if err := ben.Control(anna.id()); err == nil {
		t.Error("a friend controls it out of the blue")
	}
	// The same without the app's own check.
	ch, err := ben.node.Friends()[0].Open(controlService, []byte(withSize))
	ok(t, err)
	b := make([]byte, 100)
	n, _ := ch.Read(b)
	if !strings.Contains(string(b[:n]), "not allowed") || len(anna.state().ScreenAsks) != 0 {
		t.Error(string(b[:n]))
	}
	// Anna offers her screen, without Ben being allowed to ask.
	anna.call(Request{Do: "screen.offer", ID: ben.id()})
	until(t, "offered", func() bool { l := ben.state().ScreenOffers; return len(l) == 1 && l[0].Name == "Anna" })
	ben.call(Request{Do: "screen.watch", ID: anna.id()})
	ben.sees2(t)
	if len(ben.state().ScreenOffers) != 0 {
		t.Error("the offer is still there")
	}
	over := make(chan error, 1)
	control := func(yes bool) error {
		go func() { over <- ben.Control(anna.id()) }()
		until(t, "asked", func() bool { l := anna.state().ScreenAsks; return len(l) == 1 && l[0].Hands && l[0].Name == "Ben" })
		if _, err := anna.Call(Request{Do: "screen.answer", ID: ben.id(), Yes: true}); err == nil {
			t.Error("the answer to another question counts")
		}
		anna.call(Request{Do: "screen.answer", ID: ben.id(), Kind: "control", Yes: yes})
		return <-over
	}
	if control(false) == nil {
		t.Error("no was not taken")
	}
	ben.Input(anna.id(), remote.Event{Text: "x"})
	ok(t, control(true))
	until(t, "shown", func() bool { return anna.state().Watchers[0].Hands && ben.state().Watching.Hands })
	ben.Input(anna.id(), remote.Event{Place: []float64{0.5, 1}})
	ben.Input(anna.id(), remote.Event{Button: "left", Down: true})
	until(t, "done", func() bool { return k.all() == "place 500 500 button 0 true" })
	// Stopping the screen ends this too, and lets go of the button.
	anna.call(Request{Do: "screen.stop", ID: ben.id()})
	until(t, "ended", func() bool { return strings.HasSuffix(k.all(), "button 0 false closed") && ben.state().Watching == nil })
	if ben.Control(anna.id()) == nil {
		t.Error("goes on")
	}
	// An offer that is not taken, and one that is taken twice.
	anna.call(Request{Do: "screen.offer", ID: ben.id()})
	until(t, "offered", func() bool { return len(ben.state().ScreenOffers) == 1 })
	ben.call(Request{Do: "screen.decline", ID: anna.id()})
	if len(ben.state().ScreenOffers) != 0 {
		t.Error("still offered")
	}
}

// What was agreed to ends if the screen is not seen again in time.
func TestHandsEndWithoutScreen(t *testing.T) {
	old := agreedFor
	agreedFor = 2 * time.Second
	t.Cleanup(func() { agreedFor = old })
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	anna.hand = &desk{done: make(chan struct{})}
	anna.withScreen()
	befriended(t, anna, ben)
	anna.call(Request{Do: "screen.offer", ID: ben.id()})
	ch, err := ben.node.Friends()[0].Open(controlService, []byte(withSize))
	ok(t, err)
	until(t, "asked", func() bool { return len(anna.state().ScreenAsks) == 1 })
	anna.call(Request{Do: "screen.answer", ID: ben.id(), Kind: "control", Yes: true})
	until(t, "controls", anna.beingControlled)
	until(t, "ended", func() bool { return !anna.beingControlled() })
	ch.Close()
	anna.mu.Lock()
	defer anna.mu.Unlock()
	if len(anna.hands) != 0 {
		t.Error("the yes counts for the next time too")
	}
}

func TestScreenDirect(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	p := anna.Profile
	ok(t, anna.Stop())
	var closed atomic.Int32
	anna.screen = func(context.Context, remote.Tokens) (screen.Source, error) {
		return &countedWall{wall{done: make(chan struct{})}, &closed}, nil
	}
	anna.start(p)
	for _, d := range []*dev{anna, ben} {
		d.o.DirectAlways = true
	}
	befriended(t, anna, ben)
	choice := DirectChoice{On: true}
	choice.STUN = []string{"127.0.0.1:9"} // nobody outside is asked
	watch := func() {
		anna.call(Request{Do: "screen.offer", ID: ben.id()})
		until(t, "offered", func() bool { return len(ben.state().ScreenOffers) == 1 })
		ben.call(Request{Do: "screen.watch", ID: anna.id()})
		ben.sees2(t)
	}
	way := func() string {
		if x := ben.state().Watching; x != nil {
			return x.Way
		}
		return ""
	}
	// If only one of them wants it, it stays on the link.
	ben.call(Request{Do: "screen.direct", Direct: choice})
	watch()
	until(t, "refused", func() bool { ben.mu.Lock(); defer ben.mu.Unlock(); return len(ben.noDirect) == 1 })
	if way() != "tor" || ben.state().Watching == nil {
		t.Error("way", way())
	}
	ben.call(Request{Do: "screen.end"})
	until(t, "ended", func() bool { return len(anna.state().Watchers) == 0 })

	anna.call(Request{Do: "screen.direct", Direct: choice})
	ben.call(Request{Do: "screen.direct", Direct: choice})
	watch()
	until(t, "direct", func() bool { return way() == "network" || way() == "direct" })
	ben.sees2(t)
	if l := anna.state().Watchers; len(l) != 1 {
		t.Error("watchers", l)
	}
	if n := closed.Load(); n != 1 {
		t.Error("the source was opened or closed again", n)
	}
	// Ben stops, and may not come back without being asked in again.
	ben.call(Request{Do: "screen.end"})
	until(t, "ended", func() bool {
		anna.mu.Lock()
		defer anna.mu.Unlock()
		_, ok := anna.agreed[ben.id()]
		return !ok && len(anna.watchers) == 0
	})
	until(t, "closed", func() bool { return closed.Load() == 2 })

	// Anna stops.
	watch()
	until(t, "direct", func() bool { return way() == "network" || way() == "direct" })
	anna.call(Request{Do: "screen.stop", ID: ben.id()})
	until(t, "stopped", func() bool { return ben.state().Watching == nil && len(anna.state().Watchers) == 0 })

	if _, err := ben.Call(Request{Do: "screen.direct", Direct: DirectChoice{Settings: direct.Settings{TURN: "nonsense"}}}); err == nil {
		t.Error("accepts nonsense")
	}
	turn := DirectChoice{Settings: direct.Settings{TURN: "turn:127.0.0.1:9", User: "u", Password: "p"}}
	ben.call(Request{Do: "screen.direct", Direct: turn})
	if ben.state().Direct.Password != "" {
		t.Error("shows the password")
	}
	turn.On, turn.Password = true, ""
	ben.call(Request{Do: "screen.direct", Direct: turn})
	if ben.direct.Password != "p" {
		t.Error("lost the password")
	}
	if !ben.state().Direct.On {
		t.Error("it changed the choice")
	}
}

// The desktop asks when a permission is given, not once nobody is there.
func TestAskAhead(t *testing.T) {
	a, b := linked(t)
	var asked atomic.Int32
	var remember atomic.Bool
	p := a.Profile
	ok(t, a.Stop())
	a.asks = true
	a.screen = func(ctx context.Context, k remote.Tokens) (screen.Source, error) {
		asked.Add(1)
		k.Save(map[bool]string{true: "again"}[remember.Load()])
		return openWall(ctx, k)
	}
	a.start(p)
	allow := func(yes bool) { a.call(Request{Do: "screen.allow", ID: b.id(), Yes: yes}) }
	allow(true)
	for n := range a.notes {
		if n.Title == "Your desktop will ask each time" {
			break
		}
	}
	allow(false)
	if asked.Load() != 1 {
		t.Error("asked", asked.Load())
	}
	remember.Store(true)
	allow(true)
	until(t, "asked again", func() bool { return asked.Load() == 2 && remoteTokens{a.App, screenFile}.Load() == "again" })
	allow(false)
	allow(true) // it knows now
	until(t, "quiet", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.doing["ask "+screenFile] == nil })
	if asked.Load() != 2 {
		t.Error("asked", asked.Load())
	}
}

// The user stops it while the desktop still opens the screen for a new link.
func TestScreenStoppedWhileOpening(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	opening, open := make(chan bool, 1), make(chan bool)
	p := anna.Profile
	ok(t, anna.Stop())
	anna.screen = func(context.Context, remote.Tokens) (screen.Source, error) {
		opening <- true
		<-open
		return &wall{done: make(chan struct{})}, nil
	}
	anna.start(p)
	befriended(t, anna, ben)
	anna.call(Request{Do: "screen.offer", ID: ben.id()})
	ch, err := ben.node.Friends()[0].Open(screenService, []byte(`{"do":"again"}`))
	ok(t, err)
	defer ch.Close()
	<-opening
	anna.stopWatchers(ben.id())
	close(open)
	first := make([]byte, 1)
	if _, err := io.ReadFull(ch, first); err == nil && first[0] == 0 {
		t.Error("the screen is shown after all")
	}
}
