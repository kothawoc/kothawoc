package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"personalsync/sound"
)

func TestMoved(t *testing.T) {
	l := []Player{{Playing: true, Length: 100, Position: 95}, {Length: 100, Position: 95}, {Playing: true}}
	m := moved(l, 3*time.Second)
	if m[0].Position != 98 || m[1] != l[1] || m[2] != l[2] || l[0].Position != 95 || moved(l, time.Hour)[0].Position != 100 {
		t.Error(m)
	}
	x := m[0]
	if x.Position = 99; !unmoved(x, m[0]) {
		t.Error("a second is nothing")
	}
	if x.Position = 90; unmoved(x, m[0]) {
		t.Error("it was moved")
	}
}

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
	if a.mediaDo(b.id(), "vlc", "seek", 5) == nil {
		t.Error("jumped where that is not possible")
	}
	song.CanSeek, song.Length, song.Position = true, 200, 60
	play <- []Player{song}
	until(t, "a second later", func() bool { l := d().Players; return len(l) == 1 && l[0].Position > 60 && l[0].Position < 90 })
	ok(t, a.mediaDo(b.id(), "vlc", "seek", 150))
	if s := <-done; s != "vlc seek 150" {
		t.Error(s)
	}
	if a.mediaDo(b.id(), "vlc", "seek", 201) == nil {
		t.Error("beyond the end")
	}
	song.Position = 150
	play <- []Player{song}
	until(t, "jumped", func() bool { return d().Players[0].Position >= 150 })
	for i := range 20 { // the last one counts
		song.Volume = i
		play <- []Player{song}
	}
	until(t, "changed", func() bool { l := d().Players; return len(l) == 1 && l[0].Volume == 19 })
	ok(t, b.allowMedia(a.id(), false))
	until(t, "taken back", func() bool { return len(d().Players) == 0 })
}

func TestSpeakers(t *testing.T) {
	a, b := linked(t) // b has the loudspeakers
	done, there := make(chan string, 9), make(chan []sound.Speaker)
	p := b.Profile
	ok(t, b.Stop())
	b.speaker = func(id, action string, value int) error { done <- fmt.Sprint(id, " ", action, " ", value); return nil }
	b.watchSpeakers = func(ctx context.Context, changed func([]sound.Speaker)) {
		for {
			select {
			case l := <-there:
				changed(l)
			case <-ctx.Done():
				return
			}
		}
	}
	b.start(p)
	until(t, "gone", func() bool { return len(a.node.Links()) == 0 })
	relink(a, b)
	there <- []sound.Speaker{{ID: "box", Name: "Box", Volume: 40, Used: true}, {ID: "phones", Name: "Head\nphones", Volume: 130}}
	shown := func() []sound.Speaker { return a.state().Devices[0].Speakers }
	if a.mediaDo(b.id(), "box", "loud", 5) == nil || len(shown()) > 0 {
		t.Error("without leave")
	}
	ok(t, b.allowMedia(a.id(), true))
	until(t, "shown", func() bool {
		l := shown()
		return len(l) == 2 && l[0].Used && l[1].Name == "Head phones" && l[1].Volume == 100
	})
	ok(t, a.mediaDo(b.id(), "phones", "speaker", 0))
	if s := <-done; s != "phones speaker 0" {
		t.Error(s)
	}
	for _, x := range []error{a.mediaDo(b.id(), "gone", "speaker", 0), a.mediaDo(b.id(), "box", "loud", 101), a.mediaDo(b.id(), "box", "play", 0)} {
		if x == nil {
			t.Error("accepted")
		}
	}
	there <- nil
	until(t, "unplugged", func() bool { return len(shown()) == 0 })
}
