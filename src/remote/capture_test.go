package remote

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// all collects events until nothing comes for a while.
func all(c Capture, quiet time.Duration) string {
	var l []string
	var x, y float64
	move := func() {
		if x != 0 || y != 0 {
			l = append(l, fmt.Sprintf("move %g %g", x, y))
		}
		x, y = 0, 0
	}
	for {
		select {
		case e := <-c.Events():
			if m := e.Event.Move; m != nil {
				x, y = x+m[0], y+m[1]
				continue
			}
			move()
			switch v := e.Event; {
			case e.Side != "":
				l = append(l, fmt.Sprintf("%s %.1f", e.Side, e.At))
			case e.Back:
				l = append(l, "back")
			case v.Scroll != nil:
				l = append(l, fmt.Sprint("scroll ", v.Scroll))
			case v.Button != "":
				l = append(l, fmt.Sprint(v.Button, " ", v.Down))
			default:
				l = append(l, fmt.Sprint(v.Code, " ", v.Down))
			}
		case <-time.After(quiet):
			move()
			return strings.Join(l, ", ")
		}
	}
}

func check(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %s\nnot: %s", what, got, want)
	}
}

func TestCaptureX11(t *testing.T) {
	xvfb(t)
	ctx := context.Background()
	d, err := Open(ctx, noTokens{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	c, err := OpenCapture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	const quiet = 300 * time.Millisecond
	d.Place(400, 300)
	c.Watch(ctx, []string{SideRight})
	time.Sleep(quiet)
	d.Move(-1000, 0) // that side is not wanted
	check(t, "left", all(c, quiet), "")
	d.Place(400, 300)
	time.Sleep(100 * time.Millisecond)
	d.Button(Left, true)
	d.Move(1000, 0)
	check(t, "dragging", all(c, quiet), "")
	d.Button(Left, false)
	check(t, "leaves", all(c, quiet), "right 0.5")
	for range 100 { // further than the screen is wide
		d.Move(20, 3)
		time.Sleep(time.Millisecond)
	}
	check(t, "moves", all(c, quiet), "move 2000 300")
	d.Button(Back, true)
	d.Button(Back, false)
	d.Scroll(0, -30)
	d.Code(30, true)
	time.Sleep(time.Second) // it repeats
	d.Code(30, false)
	check(t, "does", all(c, quiet), "back true, back false, scroll [0 -15], scroll [0 -15], 30 true, 30 false")
	c.Release(.25)
	time.Sleep(50 * time.Millisecond)
	check(t, "back", all(c, quiet), "")
	d.Code(30, true)
	d.Code(30, false)
	check(t, "nothing", all(c, quiet), "")
	d.Move(50, 0)
	check(t, "again", all(c, quiet), "right 0.2")
	for _, k := range []uint16{125, 42, 1} {
		d.Code(k, true)
	}
	for _, k := range []uint16{125, 42, 1} {
		d.Code(k, false)
	}
	check(t, "escape", all(c, quiet), "125 true, 42 true, back")
	c.Close()
	select {
	case <-c.Done():
	case <-time.After(time.Second):
		t.Error("goes on")
	}
}

func TestBarriers(t *testing.T) {
	// Two screens, the right one smaller and lower.
	z := []zone{{1920, 1080, 0, 0}, {1000, 600, 1920, 480}}
	var got []string
	for _, b := range barriers(z, []string{SideLeft, SideRight, SideAbove, SideBelow}) {
		got = append(got, fmt.Sprint(b.side, b.x1, b.y1, b.x2, b.y2))
	}
	want := []string{"left0 0 0 1079", "above0 0 1919 0", "below0 1080 1919 1080", "right2920 480 2920 1079", "below1920 1080 2919 1080"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// See TestReal.
func TestRealCapture(t *testing.T) {
	if os.Getenv("REMOTE_TEST") == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	d, err := openPortal(ctx, &kept{}, func() []Screen { return []Screen{{W: 1000, H: 700}} })
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	go func() { // the user says yes
		time.Sleep(2500 * time.Millisecond)
		d.Code(28, true)
		d.Code(28, false)
	}()
	c, err := capturePortal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	d.Place(500, 350)
	if err := c.Watch(ctx, []string{SideRight}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		for range 60 {
			d.Move(10, 0)
			time.Sleep(3 * time.Millisecond)
		}
		t.Log(i, "leaves:", all(c, 400*time.Millisecond))
		d.Move(100, 20)
		d.Button(Left, true)
		d.Button(Left, false)
		d.Scroll(0, 15)
		d.Code(30, true)
		d.Code(30, false)
		t.Log("does:", all(c, 400*time.Millisecond))
		t.Log("release:", c.Release(.25))
		d.Code(48, true)
		d.Code(48, false)
		t.Log("after:", all(c, 400*time.Millisecond))
	}
}

// The pointer must stay once nobody wants it to leave. KDE's portal does not do
// what Disable says (6.3.5), and the pointer was then lost.
func TestRealCaptureOff(t *testing.T) {
	if os.Getenv("REMOTE_TEST") == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	d, err := openPortal(ctx, &kept{}, func() []Screen { return []Screen{{W: 1000, H: 700}} })
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	go func() { // the user says yes
		time.Sleep(2500 * time.Millisecond)
		d.Code(28, true)
		d.Code(28, false)
	}()
	c, err := capturePortal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	push := func() string {
		for range 70 {
			d.Move(10, 0)
			time.Sleep(3 * time.Millisecond)
		}
		return all(c, 300*time.Millisecond)
	}
	// KWin itself tells whether it has the pointer, as nobody else does.
	b, err := dbus.SessionBus()
	if err != nil {
		t.Fatal(err)
	}
	b.AddMatchSignal(dbus.WithMatchInterface("org.kde.KWin.EIS.InputCapture"))
	news := make(chan *dbus.Signal, 100)
	b.Signal(news)
	var times, has int
	captured := func() (int, int) {
		time.Sleep(200 * time.Millisecond)
		for len(news) > 0 {
			switch s := <-news; s.Name[strings.LastIndex(s.Name, ".")+1:] {
			case "activated":
				times++
				has++
			case "deactivated":
				has--
			}
		}
		return times, has
	}
	for i := range 4 {
		d.Place(500, 350)
		if err := c.Watch(ctx, []string{SideRight}); err != nil {
			t.Fatal(err)
		}
		if l := push(); !strings.HasPrefix(l, SideRight+" ") {
			t.Fatal(i, "does not leave: ", l)
		}
		if i < 2 { // or else it is away when this ends
			if err := c.Release(.5); err != nil {
				t.Fatal(err)
			}
		}
		if i == 1 {
			d.Move(100, 0) // it leaves again just then
		}
		if err := c.Watch(ctx, nil); err != nil {
			t.Fatal(err)
		}
		n, has := captured()
		if n == 0 || has != 0 {
			t.Fatal(i, "it was not given back", n, has)
		}
		for range 2 {
			d.Place(500, 350)
			push()
			time.Sleep(time.Second) // nothing sets the edges again
		}
		if m, has := captured(); m != n || has != 0 {
			t.Fatal(i, "it is lost at the edge", m-n, has)
		}
	}
}

// With screens of different sizes, the pointer never comes back between or beside them.
func TestEntry(t *testing.T) {
	z := []zone{{1920, 1080, 0, 0}, {1000, 600, 1920, 480}}
	for _, c := range []struct {
		side string
		at   float64
		x, y float64
	}{
		{SideLeft, 0.5, inside, 539.5},
		{SideRight, 0.75, 2920 - inside, 809.25},
		{SideRight, 0, 2920 - inside, 480}, // above the small one
		{SideAbove, 0, 0, inside},
		{SideAbove, 0.7, 1919, inside}, // the large one is nearer than the small one below
		{SideBelow, 1, 2919, 1080 - inside},
	} {
		if x, y := entry(z, c.side, c.at); x != c.x || y != c.y {
			t.Errorf("%s at %v: %v, %v", c.side, c.at, x, y)
		}
	}
}
