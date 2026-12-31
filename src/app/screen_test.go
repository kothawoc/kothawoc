package app

import (
	"context"
	"encoding/binary"
	"strings"
	"sync"
	"testing"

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
