package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestSound(t *testing.T) {
	a, b := linked(t) // a has the sound, b plays it
	var loud, recording atomic.Int64
	p := a.Profile
	ok(t, a.Stop())
	a.record = func(ctx context.Context, take func([]float32)) error {
		recording.Add(1)
		defer recording.Add(-1)
		s := make([]float32, 1920)
		for i := range s {
			s[i] = float32(i%100)/200 - .25
		}
		for sleep(ctx, 20*time.Millisecond) {
			take(s)
		}
		return ctx.Err()
	}
	a.start(p)
	q := b.Profile
	ok(t, b.Stop())
	b.play = func(ctx context.Context, fill func([]float32)) error {
		s := make([]float32, 1920)
		for sleep(ctx, 20*time.Millisecond) {
			fill(s)
			for _, x := range s {
				if x > .1 {
					loud.Add(1)
					break
				}
			}
		}
		return ctx.Err()
	}
	b.start(q)
	relink(a, b)
	of := func(d *dev) Device { return d.state().Devices[0] }
	until(t, "known", func() bool { return of(b).HasSound && of(a).HasSpeaker })
	play := Request{Do: "sound", ID: a.id(), Action: "play"}
	if _, err := b.Call(play); err == nil || recording.Load() > 0 {
		t.Error("without leave", err)
	}
	ok(t, a.allowSound(b.id(), true))
	_, err := b.Call(play)
	ok(t, err)
	until(t, "sound", func() bool { return loud.Load() > 3 && of(b).Heard && of(a).Hears })
	if a.playSound(b.Profile.ID) == nil {
		t.Error("in a circle")
	}
	// It goes on over a new link.
	for _, l := range a.node.Links() {
		l.Close()
	}
	until(t, "lost", func() bool { return len(a.node.Links()) == 0 && recording.Load() == 0 })
	relink(a, b)
	loud.Store(0)
	until(t, "sound again", func() bool { return loud.Load() > 3 })
	ok(t, a.allowSound(b.id(), false))
	until(t, "taken back", func() bool { return recording.Load() == 0 && !of(b).Heard && !of(a).Hears })

	// The one with the sound can also begin, without that, and end it.
	ok(t, a.giveSound(b.id()))
	loud.Store(0)
	until(t, "given", func() bool { return loud.Load() > 3 })
	_, err = a.Call(Request{Do: "sound", ID: b.id(), Action: "stop"})
	ok(t, err)
	until(t, "stopped", func() bool { return recording.Load() == 0 && !of(b).Heard })
	if _, err := b.Call(play); err == nil {
		t.Error("still allowed")
	}
	ok(t, a.giveSound(b.id()))
	_, err = b.Call(Request{Do: "sound", Action: "quiet"})
	ok(t, err)
	until(t, "quiet", func() bool { return recording.Load() == 0 && !of(a).Hears })
	if _, err := b.Call(play); err == nil {
		t.Error("still offered")
	}
	if b.giveSound(a.id()) == nil {
		t.Error("gives what it has not")
	}
}
