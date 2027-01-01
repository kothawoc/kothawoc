package app

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClipPicture(t *testing.T) {
	a, b := linked(t)
	var file bytes.Buffer
	ok(t, png.Encode(&file, image.NewGray(image.Rect(0, 0, 300, 200))))
	send := func(r Request) error {
		r.Do, r.ID = "clipboard.send", b.id()
		_, err := a.Call(r)
		return err
	}
	ok(t, send(Request{Action: "current", Text: "not this", Picture: file.Bytes()}))
	if got := <-b.pictures; !bytes.Equal(got, file.Bytes()) {
		t.Error("other picture", len(got))
	}
	for n := range b.notes {
		if strings.Contains(n.Text, "picture") {
			break
		}
	}
	ok(t, send(Request{Picture: file.Bytes()}))
	<-b.pictures
	if send(Request{Picture: []byte("nonsense")}) == nil {
		t.Error("nonsense was sent")
	}
	// The other side looks as well, and takes none that nobody sent by hand.
	ok(t, a.shareClip(b.id(), true))
	ok(t, b.shareClip(a.id(), true))
	for _, m := range []clipMessage{{Type: "png"}, {Type: "png", Auto: true}, {Type: "gif"}} {
		what := file.Bytes()
		if m == (clipMessage{Type: "png"}) {
			what = []byte("nonsense")
		}
		if err := a.sendClip(b.Profile.ID, what, m); err == nil {
			t.Error("was taken", m)
		}
	}
	if len(b.pictures)+len(b.clips) > 0 {
		t.Error("something arrived")
	}
}

// What was copied last counts, also if the one before takes long to arrive.
func TestClipboardOrder(t *testing.T) {
	a, b := linked(t)
	ok(t, a.shareClip(b.id(), true))
	ok(t, b.shareClip(a.id(), true))
	until(t, "both", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.autoClips[b.id()]
	})
	first, slow := make(chan bool), make(chan bool)
	var mu sync.Mutex
	var got []string
	b.o.SetClipboard = func(s string) error {
		if s == "one" {
			close(first)
			<-slow
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, s)
		return nil
	}
	a.ClipChanged("one")
	<-first
	a.ClipChanged("two")
	time.Sleep(300 * time.Millisecond)
	close(slow)
	until(t, "the last one", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 2 })
	if got[1] != "two" {
		t.Error(got)
	}
}
