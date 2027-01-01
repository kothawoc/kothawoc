package app

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"personalsync/remote"
)

// desk writes down what is done.
type desk struct {
	mu   sync.Mutex
	log  []string
	done chan struct{}
}

func (d *desk) add(f string, a ...any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.log = append(d.log, fmt.Sprintf(f, a...))
	return nil
}
func (d *desk) all() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.log, " ")
}
func (d *desk) Move(x, y float64) error                 { return d.add("move %g %g", x, y) }
func (d *desk) Scroll(x, y float64) error               { return d.add("scroll %g %g", x, y) }
func (d *desk) Button(b remote.Button, down bool) error { return d.add("button %d %t", b, down) }
func (d *desk) Key(s uint32, down bool) error           { return d.add("key %x %t", s, down) }
func (d *desk) Code(c uint16, down bool) error          { return d.add("code %d %t", c, down) }
func (d *desk) Place(x, y float64) error                { return d.add("place %g %g", x, y) }
func (d *desk) Size() (w, h float64)                    { return 1001, 501 }
func (d *desk) Done() <-chan struct{}                   { return d.done }
func (d *desk) Close() error                            { return d.add("closed") }

func TestRemoteControl(t *testing.T) {
	a, b := linked(t)
	if err := a.Control(b.id()); err == nil || !strings.Contains(err.Error(), "cannot be controlled") {
		t.Error(err)
	}
	p := b.Profile
	ok(t, b.Stop())
	k := &desk{done: make(chan struct{})}
	b.hand = k
	b.start(p)
	until(t, "gone", func() bool { return len(a.node.Links()) == 0 })
	relink(a, b)
	if err := a.Control(b.id()); err == nil || !strings.Contains(err.Error(), "not allowed there yet") {
		t.Error(err)
	}
	a.Input(b.id(), remote.Event{Text: "x"}) // goes nowhere
	ok(t, b.allowControl(a.id(), true))
	ok(t, a.Control(b.id()))
	until(t, "shown", func() bool { return b.state().Devices[0].Controls && a.state().Devices[0].Controlled })
	if n := <-b.notes; n.From != "a" || !strings.Contains(n.Title, "Controls") {
		t.Error(n)
	}
	for _, e := range []remote.Event{
		{Move: []float64{1, 2}}, {Button: "left"}, {Text: "a\u00e9\u20ac"}, {Key: "C", Mods: []string{"ctrl"}}, {Key: "nonsense"},
		{Move: []float64{1e9, 0}}, {}, {Scroll: []float64{0, -3}},
		{Scroll: []float64{0, 3}, Mods: []string{"ctrl"}}, {Button: "left", Down: true, Mods: []string{"shift"}}, {Button: "left", Up: true},
		{Button: "right", Down: true, Mods: []string{"ctrl"}},
	} {
		a.Input(b.id(), e)
	}
	want := "move 1 2 button 0 true button 0 false key 61 true key 61 false key e9 true key e9 false key 20ac true key 20ac false " +
		"key ffe3 true key 63 true key 63 false key ffe3 false scroll 0 -3 " +
		"key ffe3 true scroll 0 3 key ffe3 false key ffe1 true button 0 true button 0 false key ffe1 false key ffe3 true button 2 true"
	until(t, "done", func() bool { return k.all() == want })
	// Taking it back ends it at once, and lets go of the button.
	ok(t, b.allowControl(a.id(), false))
	until(t, "ended", func() bool {
		return k.all() == want+" button 2 false key ffe3 false closed" && !b.state().Devices[0].Controls && !a.state().Devices[0].Controlled
	})
	a.Input(b.id(), remote.Event{Text: "x"})

	// It adds up what a slow link cannot carry.
	ok(t, b.allowControl(a.id(), true))
	ok(t, a.Control(b.id()))
	for range 5000 {
		a.Input(b.id(), remote.Event{Move: []float64{1, 1}})
	}
	sum := func() (x float64) {
		k.mu.Lock()
		defer k.mu.Unlock()
		for _, s := range k.log {
			var v, w float64
			if n, _ := fmt.Sscanf(s, "move %g %g", &v, &w); n == 2 {
				x += v
			}
		}
		return x
	}
	until(t, "all of it", func() bool { return sum() == 5001 })
	// It goes on when the link is replaced.
	for _, l := range a.node.Links() {
		l.Close()
	}
	until(t, "lost", func() bool { return !b.state().Devices[0].Controls })
	a.Input(b.id(), remote.Event{Text: "z"})
	relink(a, b)
	until(t, "goes on", func() bool {
		return strings.HasSuffix(k.all(), "closed key 7a true key 7a false") && a.state().Devices[0].Controlled && b.state().Devices[0].Controls
	})
	a.EndControl(b.id())
	until(t, "ended here", func() bool { return strings.HasSuffix(k.all(), "closed") && !b.state().Devices[0].Controls })
	// And when the desktop ends it.
	ok(t, a.Control(b.id()))
	close(k.done)
	until(t, "ended by the desktop", func() bool { return !a.state().Devices[0].Controlled })
}
