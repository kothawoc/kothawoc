package remote

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

type noTokens struct{}

func (noTokens) Load() string { return "" }
func (noTokens) Save(string)  {}

// This uses an X server of its own, never the user's.
func TestX11(t *testing.T) {
	xvfb(t)
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s := xproto.Setup(c).DefaultScreen(c)
	win, _ := xproto.NewWindowId(c)
	xproto.CreateWindow(c, s.RootDepth, win, s.Root, 0, 0, 800, 600, 0, xproto.WindowClassInputOutput, s.RootVisual, xproto.CwEventMask,
		[]uint32{xproto.EventMaskKeyPress | xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease})
	xproto.MapWindowChecked(c, win).Check()
	xproto.SetInputFocusChecked(c, xproto.InputFocusParent, win, 0).Check()
	d, err := Open(context.Background(), noTokens{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHand(d)
	at := func() (int16, int16) {
		p, err := xproto.QueryPointer(c, s.Root).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return p.RootX, p.RootY
	}
	x0, y0 := at()
	for range 4 {
		h.Do(Event{Move: []float64{2.5, -10}})
	}
	if x1, y1 := at(); x1-x0 != 10 || y1-y0 != -40 {
		t.Error(x1-x0, y1-y0)
	}
	next := func() xgb.Event {
		got := make(chan xgb.Event, 1)
		go func() { e, _ := c.WaitForEvent(); got <- e }()
		select {
		case e := <-got:
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("nothing happened")
			return nil
		}
	}
	var typed bytes.Buffer
	const text = "aB1!\u00e9\u20ac\u4e2d"
	go h.Do(Event{Text: text})
	for typed.Len() < len(text) {
		k, ok := next().(xproto.KeyPressEvent)
		if !ok {
			continue
		}
		m, err := xproto.GetKeyboardMapping(c, k.Detail, 1).Reply()
		if err != nil {
			t.Fatal(err)
		}
		sym := m.Keysyms[0]
		if k.State&xproto.ModMaskShift != 0 {
			sym = m.Keysyms[1]
		}
		switch {
		case sym >= 0xffe1 && sym <= 0xffee: // shift itself
		case sym > 0x01000000:
			typed.WriteRune(rune(sym - 0x01000000))
		default:
			typed.WriteRune(rune(sym))
		}
	}
	if typed.String() != text {
		t.Errorf("%q", typed.String())
	}
	time.Sleep(100 * time.Millisecond) // for the last key to be let go
	h.Do(Event{Scroll: []float64{0, 10}})
	h.Do(Event{Scroll: []float64{0, 10}})
	if e, ok := next().(xproto.ButtonPressEvent); !ok || e.Detail != 5 {
		t.Error(e)
	}
	next()
	h.Do(Event{Button: "right", Down: true})
	if e, ok := next().(xproto.ButtonPressEvent); !ok || e.Detail != 3 {
		t.Error(e)
	}
	h.Close()
	if e, ok := next().(xproto.ButtonReleaseEvent); !ok || e.Detail != 3 {
		t.Error(e)
	}
	select {
	case <-d.Done():
	case <-time.After(5 * time.Second):
		t.Error("goes on")
	}
}

// xvfb starts an X server for a test.
func xvfb(t *testing.T) {
	r, w, _ := os.Pipe()
	x := exec.Command("Xvfb", "-displayfd", "3", "-screen", "0", "800x600x24", "-nolisten", "tcp")
	x.ExtraFiles = []*os.File{w}
	if err := x.Start(); err != nil {
		t.Skip(err)
	}
	w.Close()
	t.Cleanup(func() { x.Process.Kill(); x.Wait() })
	b := make([]byte, 20)
	n, err := r.Read(b)
	if err != nil {
		t.Skip("no X server")
	}
	t.Setenv("DISPLAY", ":"+strings.TrimSpace(string(b[:n])))
	t.Setenv("WAYLAND_DISPLAY", "")
}
