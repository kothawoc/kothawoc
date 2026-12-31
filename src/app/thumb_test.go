package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"
)

func paint(t *testing.T, w, h int, c color.Color) string {
	p := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(p, p.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	var b bytes.Buffer
	ok(t, png.Encode(&b, p))
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestShrink(t *testing.T) {
	for _, x := range []struct{ w, h, toW, toH int }{{1200, 600, 400, 200}, {30, 20, 30, 20}, {3000, 1, 400, 1}, {401, 401, 400, 400}} {
		b, _ := base64.StdEncoding.DecodeString(paint(t, x.w, x.h, color.NRGBA{200, 0, 0, 255}))
		s, err := shrink(b)
		ok(t, err)
		p, err := jpeg.Decode(bytes.NewReader(s))
		ok(t, err)
		r, g, _, _ := p.At(0, 0).RGBA()
		if p.Bounds().Dx() != x.toW || p.Bounds().Dy() != x.toH || r>>8 < 190 || r>>8 > 210 || g>>8 > 10 {
			t.Error(x, p.Bounds(), r>>8, g>>8)
		}
	}
	b, _ := base64.StdEncoding.DecodeString(paint(t, 5000, 5000, color.White))
	if _, err := shrink(b); err == nil {
		t.Error("too large")
	}
	if _, err := shrink([]byte("GIF89a nonsense")); err == nil {
		t.Error("nonsense")
	}
}

func TestPictures(t *testing.T) {
	a, b := linked(t) // b has them
	p := b.Profile
	ok(t, b.Stop())
	b.mirrorer = func(action, key, text string) error { return nil }
	b.media = func(player, action string, value int) error { return nil }
	play := make(chan []Player)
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
	ok(t, b.allowMedia(a.id(), true))
	red, blue := paint(t, 500, 500, color.NRGBA{255, 0, 0, 255}), paint(t, 60, 60, color.NRGBA{0, 0, 255, 255})
	play <- []Player{{ID: "x", Title: "Song", Art: red}, {ID: "y", Title: "Other", Art: "nonsense"}}
	until(t, "players", func() bool { return len(d().Players) == 2 })
	l := d().Players
	if l[0].Cover == "" || l[0].Art != "" || l[1].Cover != "" {
		t.Fatalf("%+v", l)
	}
	if s := a.call(Request{Do: "picture", ID: b.id(), Key: l[0].Cover}).(map[string]string)["picture"]; !strings.HasPrefix(s, "data:image/jpeg;base64,/9j/") {
		t.Error(s[:min(len(s), 60)])
	}

	// A notification waits for its picture, but not for one that is not to be seen.
	now := time.Now().UnixMilli()
	b.mirrorNow([]AppNote{{Key: "0|chat|1", App: "Chat", Title: "Mum", Time: now, Art: blue}})
	b.mu.Lock()
	name := b.appNotes["0|chat|1"].Picture
	b.mu.Unlock()
	if name == "" {
		t.Fatal("no picture")
	}
	if _, err := a.thumbOf(b.id(), name, time.Second); err == nil {
		t.Error("seen without leave")
	}
	ok(t, b.allowMirror(a.id(), true))
	n := <-a.notes
	if n.Title != "Mum" || len(n.Picture) == 0 || d().Notes[0].Picture != name || d().Notes[0].Art != "" {
		t.Errorf("%+v", n)
	}
	ok(t, b.hideApp("chat", true))
	if b.thumbFor(a.id(), name) != nil {
		t.Error("of a hidden app")
	}
	b.mirrorNow(nil)
	play <- []Player{{ID: "x", Title: "Song", Art: red}}
	until(t, "one player", func() bool { return len(d().Players) == 1 })
	b.mu.Lock()
	kept := len(b.thumbs)
	b.mu.Unlock()
	if kept != 1 {
		t.Error("kept", kept)
	}
	ok(t, b.allowMedia(a.id(), false))
	if b.thumbFor(a.id(), l[0].Cover) != nil {
		t.Error("not allowed any more")
	}
}
