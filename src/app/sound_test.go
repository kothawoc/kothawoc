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
	var silent atomic.Int64
	a.quiet = func(ctx context.Context, take func([]float32)) error {
		silent.Add(1)
		defer silent.Add(-1)
		return a.record(ctx, take)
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
	if a.playSound(a.ctx, b.Profile.ID) == nil {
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
	if silent.Load() > 0 {
		t.Error("silent without having been asked")
	}
	ok(t, b.soundDo(Request{ID: a.id(), Action: "stop"}))
	until(t, "stopped", func() bool { return recording.Load() == 0 })
	_, err = a.Call(Request{Do: "sound.quiet", Yes: true})
	ok(t, err)
	_, err = b.Call(play)
	ok(t, err)
	until(t, "silent", func() bool { return silent.Load() == 1 && a.state().Quiet && a.state().CanQuiet })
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

// A friend who sees the screen can also hear it, after a question of its own.
func TestSoundOfScreen(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	var recording, playing atomic.Int64
	anna.record = func(ctx context.Context, take func([]float32)) error {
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
	anna.withScreen()
	q := ben.Profile
	ok(t, ben.Stop())
	ben.play = func(ctx context.Context, fill func([]float32)) error {
		playing.Add(1)
		defer playing.Add(-1)
		s := make([]float32, 1920)
		for sleep(ctx, 20*time.Millisecond) {
			fill(s)
		}
		return ctx.Err()
	}
	ben.start(q)
	befriended(t, anna, ben)
	hear := func(yes bool) error {
		_, err := ben.Call(Request{Do: "screen.sound", ID: anna.id(), Yes: yes})
		return err
	}
	if hear(true) == nil {
		t.Error("without the screen")
	}
	if err := ben.playSound(ben.ctx, anna.Profile.ID); err == nil || recording.Load() > 0 {
		t.Error("the other side did not look", err)
	}
	// Friends cannot make sounds here.
	if err := anna.tell(ben.Profile.ID, soundService, soundMessage{Do: "offer"}); err == nil || playing.Load() > 0 {
		t.Error("a friend plays something", err)
	}
	see := func() {
		anna.call(Request{Do: "screen.offer", ID: ben.id()})
		until(t, "offered", func() bool { return len(ben.state().ScreenOffers) == 1 })
		ben.call(Request{Do: "screen.watch", ID: anna.id()})
		ben.sees2(t)
	}
	see()
	over := make(chan error, 1)
	ask := func(yes bool) error {
		go func() { over <- hear(true) }()
		until(t, "asked", func() bool { l := anna.state().ScreenAsks; return len(l) == 1 && l[0].Sound && !l[0].Hands })
		anna.call(Request{Do: "screen.answer", ID: ben.id(), Kind: "sound", Yes: yes})
		return <-over
	}
	if ask(false) == nil || recording.Load() > 0 {
		t.Error("no was not taken")
	}
	ok(t, ask(true))
	until(t, "heard", func() bool {
		return recording.Load() == 1 && playing.Load() == 1 && anna.state().Watchers[0].Sound && ben.state().Watching.Sound
	})
	ok(t, hear(false))
	until(t, "quiet", func() bool { return recording.Load() == 0 && playing.Load() == 0 && !anna.state().Watchers[0].Sound })
	ok(t, hear(true)) // it was agreed to for as long as the screen is seen
	until(t, "heard again", func() bool { return recording.Load() == 1 })
	anna.call(Request{Do: "screen.stop", ID: ben.id()})
	until(t, "ends with the screen", func() bool { return recording.Load() == 0 && playing.Load() == 0 && ben.state().Watching == nil })

	see()
	ok(t, ask(true)) // a new question
	ben.call(Request{Do: "screen.end", ID: anna.id()})
	until(t, "ends with looking", func() bool { return recording.Load() == 0 && playing.Load() == 0 })
}
