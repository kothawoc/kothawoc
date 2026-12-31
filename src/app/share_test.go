package app

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"personalsync/remote"
)

// edges is a desktop whose pointer is moved by the test.
type edges struct {
	events chan remote.Captured
	done   chan struct{}
	mu     sync.Mutex
	sides  []string
	back   []float64
}

func newEdges() *edges {
	return &edges{events: make(chan remote.Captured), done: make(chan struct{})}
}
func (e *edges) Watch(_ context.Context, s []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sides = s
	return nil
}
func (e *edges) Events() <-chan remote.Captured { return e.events }
func (e *edges) Release(at float64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.back = append(e.back, at)
	return nil
}
func (e *edges) Done() <-chan struct{} { return e.done }
func (e *edges) Close() error          { return nil }
func (e *edges) watched() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.Join(e.sides, " ")
}
func (e *edges) backs() []float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.back)
}
func (e *edges) do(ev remote.Event)         { e.events <- remote.Captured{Event: ev} }
func (e *edges) leave(s string, at float64) { e.events <- remote.Captured{Side: s, At: at} }

func TestShare(t *testing.T) {
	a, b := linked(t)
	k, ea, eb := &desk{done: make(chan struct{})}, newEdges(), newEdges()
	for d, e := range map[*dev]*edges{a: ea, b: eb} {
		p := d.Profile
		ok(t, d.Stop())
		d.hand, d.capture = k, func(context.Context) (remote.Capture, error) { return e, nil }
		d.start(p)
	}
	if err := a.setBeside(b.id(), "behind"); err == nil {
		t.Error("a strange side")
	}
	ok(t, a.setBeside(b.id(), "right"))
	ok(t, b.setBeside(a.id(), "left"))
	time.Sleep(50 * time.Millisecond)
	if ea.watched() != "" {
		t.Error("watches for one that is not there")
	}
	relink(a, b)
	until(t, "watched", func() bool { return ea.watched() == "right" && eb.watched() == "left" })

	// It is not allowed there: the pointer comes back, and the user is told.
	ea.leave("right", .5)
	until(t, "comes back", func() bool { return slices.Equal(ea.backs(), []float64{.5}) })
	if n := <-a.notes; !strings.Contains(n.Text, "not allowed there yet") {
		t.Error(n)
	}
	ea.leave("right", .5) // the same is not told again
	until(t, "comes back again", func() bool { return len(ea.backs()) == 2 })
	select {
	case n := <-a.notes:
		t.Error("told again", n)
	case <-time.After(300 * time.Millisecond):
	}
	ea.mu.Lock()
	ea.back = ea.back[1:]
	ea.mu.Unlock()
	ok(t, b.allowControl(a.id(), true))
	ea.leave("right", .5)
	until(t, "arrives", func() bool { return k.all() == "place 12 250" })
	if eb.watched() != "" {
		t.Error("the pointer could go on from there")
	}
	if !b.state().Devices[0].Controls {
		t.Error("not shown")
	}
	ea.do(remote.Event{Code: 5, Down: true})
	ea.do(remote.Event{Move: []float64{5000, 0}}) // stays at the far edge
	ea.do(remote.Event{Button: "left", Down: true})
	ea.do(remote.Event{Move: []float64{-2000, 50}}) // not while something is dragged
	ea.do(remote.Event{Button: "left", Up: true})
	if len(ea.backs()) != 1 {
		t.Error("came back")
	}
	ea.do(remote.Event{Move: []float64{-1, 0}})
	until(t, "lets go", func() bool {
		return k.all() == "place 12 250 code 5 true move 5000 0 button 0 true move -2000 50 button 0 false code 5 false"
	})
	if l := ea.backs(); len(l) != 2 || l[1] != .6 {
		t.Error(l)
	}
	until(t, "free again", func() bool { return eb.watched() == "left" && !b.state().Devices[0].Controls })

	// Again, without a new session. Then the link is lost.
	ea.leave("right", .2)
	until(t, "arrives again", func() bool { return strings.HasSuffix(k.all(), "code 5 false place 12 100") })
	ea.do(remote.Event{Code: 6, Down: true})
	until(t, "key", func() bool { return strings.HasSuffix(k.all(), "code 6 true") })
	for _, l := range a.node.Links() {
		l.Close()
	}
	until(t, "back when lost", func() bool { return len(ea.backs()) == 3 && ea.watched() == "" })
	until(t, "lets go there", func() bool { return strings.HasSuffix(k.all(), "code 6 true code 6 false closed") })

	// One at a time on each side, and off.
	ok(t, a.setBeside(b.id(), "above"))
	if s := a.state().Devices[0].Side; s != "above" {
		t.Error(s)
	}
	relink(a, b)
	until(t, "above", func() bool { return ea.watched() == "above" })
	ok(t, a.setBeside(b.id(), ""))
	until(t, "off", func() bool { return ea.watched() == "" })
	ok(t, a.setBeside(b.id(), "right"))
	until(t, "on", func() bool { return ea.watched() == "right" })
	close(ea.done)
	until(t, "told", func() bool { return strings.Contains(a.state().ShareProblem, "ended") })
}

// A phone, for example, never lets the pointer in.
func TestShareWithoutHands(t *testing.T) {
	a, b := linked(t)
	e, p := newEdges(), a.Profile
	ok(t, a.Stop())
	a.capture = func(context.Context) (remote.Capture, error) { return e, nil }
	a.start(p)
	ok(t, a.setBeside(b.id(), "left"))
	relink(a, b)
	until(t, "watched", func() bool { return e.watched() == "left" })
	e.leave("left", .5)
	if n := <-a.notes; !strings.Contains(n.Text, "switched off") {
		t.Error(n)
	}
	until(t, "off", func() bool { return e.watched() == "" && a.state().Devices[0].Side == "" && len(e.backs()) == 1 })
}
