package app

import (
	"context"
	"fmt"
	"testing"
)

func TestMedia(t *testing.T) {
	a, b := linked(t) // b plays, a controls it
	done := make(chan string, 9)
	play := make(chan []Player)
	p := b.Profile
	ok(t, b.Stop())
	b.media = func(player, action string, value int) error {
		done <- fmt.Sprint(player, " ", action, " ", value)
		return nil
	}
	b.watchMedia = func(ctx context.Context, changed func([]Player)) {
		for {
			select {
			case l := <-play:
				changed(l)
			case <-ctx.Done():
				return
			}
		}
	}
	b.start(p)
	until(t, "gone", func() bool { return len(a.node.Links()) == 0 })
	relink(a, b)
	d := func() Device { return a.state().Devices[0] }
	song := Player{ID: "vlc", Name: "VLC", Title: "Song", Playing: true, Volume: 50}
	play <- []Player{song}
	if a.mediaDo(b.id(), "vlc", "play", 0) == nil || len(d().Players) > 0 {
		t.Error("without leave")
	}
	ok(t, b.allowMedia(a.id(), true))
	until(t, "shown", func() bool { l := d().Players; return len(l) == 1 && l[0] == song })
	ok(t, a.mediaDo(b.id(), "vlc", "volume", 30))
	if s := <-done; s != "vlc volume 30" {
		t.Error(s)
	}
	for _, x := range []error{a.mediaDo(b.id(), "mpv", "play", 0), a.mediaDo(b.id(), "vlc", "eject", 0), a.mediaDo(b.id(), "vlc", "volume", 101), a.allowMedia(b.id(), true)} {
		if x == nil {
			t.Error("accepted")
		}
	}
	for i := range 20 { // the last one counts
		song.Volume = i
		play <- []Player{song}
	}
	until(t, "changed", func() bool { l := d().Players; return len(l) == 1 && l[0].Volume == 19 })
	ok(t, b.allowMedia(a.id(), false))
	until(t, "taken back", func() bool { return len(d().Players) == 0 })
}
