package remote

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/xproto"
)

// Wherever the pointer was, it is where the way says.
func TestWay(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	sizes := [][2]float64{{1920, 1080}, {1080, 1920}, {1280, 1024}, {3840, 2160}, {1707, 960}}
	most, tried, failed := 0, 0, map[holding]int{}
	for range 300 {
		var l []Screen
		for range 1 + r.IntN(4) { // each beside one before it
			z := sizes[r.IntN(len(sizes))]
			s := Screen{W: z[0], H: z[1]}
			if len(l) > 0 {
				o := l[r.IntN(len(l))]
				switch s.X, s.Y = o.X, o.Y; r.IntN(4) {
				case 0:
					s.X, s.Y = o.X+o.W, o.Y+float64(r.IntN(900)-400)
				case 1:
					s.X, s.Y = o.X-s.W, o.Y+float64(r.IntN(900)-400)
				case 2:
					s.X, s.Y = o.X+float64(r.IntN(900)-400), o.Y+o.H
				case 3:
					s.X, s.Y = o.X+float64(r.IntN(900)-400), o.Y-s.H
				}
			}
			free := true
			for _, o := range l {
				free = free && (s.X >= o.X+o.W || o.X >= s.X+s.W || s.Y >= o.Y+o.H || o.Y >= s.Y+s.H)
			}
			if free {
				l = append(l, s)
			}
		}
		if r.IntN(2) == 0 {
			for i := range l { // they start anywhere, as Qt and KWin tell
				l[i].X, l[i].Y = l[i].X+300, l[i].Y-200
			}
		}
		h := []holding{{}, {kwin: true}, {kwin: true, edge: 100, corner: true}, {kwin: true, edge: 250}}[r.IntN(4)]
		on := r.IntN(len(l))
		moves, at, ok := h.way(l, on)
		if tried++; !ok {
			failed[h]++
			continue
		}
		most = max(most, len(moves))
		for _, s := range l {
			p := spot{x: s.X + r.Float64()*(s.W-1), y: s.Y + r.Float64()*(s.H-1)}
			for _, m := range moves {
				p = h.move(l, p, m[0], m[1])
			}
			if p.x != at.x || p.y != at.y || index(l, p.x, p.y) != on {
				t.Fatal(l, h, moves, at, "is at", p)
			}
			to := l[on]
			x, y := to.X+r.Float64()*(to.W-1), to.Y+r.Float64()*(to.H-1)
			if p = h.move(l, p, x-p.x, y-p.y); math.Hypot(p.x-x, p.y-y) > 1e-6 {
				t.Fatal(l, h, "ends at", p, "not", x, y)
			}
		}
	}
	t.Log(tried, "tried, no way for", failed)
	t.Log("at most", most, "moves")
}

// A large screen, and a small one at its right, lower. The place in the middle of
// all is made to be on neither.
func TestCaptureX11Screens(t *testing.T) {
	xvfb(t)
	x, err := xgb.NewConn()
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ok(err)
	defer x.Close()
	ok(extension(x, "RANDR"))
	_, err = randr.QueryVersion(x, 1, 5).Reply()
	ok(err)
	s := xproto.Setup(x).DefaultScreen(x)
	w, h := int(s.WidthInPixels), int(s.HeightInPixels)
	there, err := randr.GetMonitors(x, s.Root, true).Reply()
	ok(err)
	var outputs []randr.Output
	for _, m := range there.Monitors {
		outputs = append(outputs, m.Outputs...)
	}
	zones := []zone{{uint32(w / 4), uint32(h), 0, 0}, {uint32(w / 4), uint32(h / 2), int32(w / 4), int32(h / 4)}}
	for i, z := range zones {
		name := fmt.Sprint("screen", i)
		a, err := xproto.InternAtom(x, false, uint16(len(name)), name).Reply()
		ok(err)
		m := randr.MonitorInfo{Name: a.Atom, X: int16(z.X), Y: int16(z.Y), Width: uint16(z.W), Height: uint16(z.H)}
		if i == 0 {
			m.Outputs, m.NOutput = outputs, uint16(len(outputs)) // so that the one that is there makes room
		}
		ok(randr.SetMonitorChecked(x, s.Root, m).Check())
	}
	c, err := captureX()
	ok(err)
	defer c.Close()
	p := c.(*xCapture)
	p.mu.Lock()
	got := fmt.Sprint(p.zones)
	p.mu.Unlock()
	check(t, "zones", got, fmt.Sprint(zones))
	d, err := openX()
	ok(err)
	defer d.Close()
	const quiet = 300 * time.Millisecond
	d.Place(float64(w/2-50), float64(h/2))
	c.Watch(context.Background(), []string{SideRight})
	time.Sleep(quiet)
	d.Move(49, 0) // to the edge of the small screen, not of the X screen
	check(t, "leaves", all(c, quiet), "right 0.5")
	r, err := xproto.QueryPointer(x, s.Root).Reply()
	ok(err)
	if z := zones[1]; int32(r.RootX) != z.X+int32(z.W/2) || int32(r.RootY) != z.Y+int32(z.H/2) {
		t.Error("kept at", r.RootX, r.RootY)
	}
	for range 50 {
		d.Move(10, 2)
		time.Sleep(time.Millisecond)
	}
	check(t, "moves", all(c, quiet), "move 500 100")
	c.Release(0) // there is no screen there
	time.Sleep(50 * time.Millisecond)
	r, err = xproto.QueryPointer(x, s.Root).Reply()
	ok(err)
	if int(r.RootX) != w/4*2-inside || int(r.RootY) != h/4 {
		t.Error("back at", r.RootX, r.RootY)
	}
}

type seen chan [2]float64

func (s seen) At(x, y string) *dbus.Error {
	var p [2]float64
	fmt.Sscan(x, &p[0])
	fmt.Sscan(y, &p[1])
	s <- p
	return nil
}

// KWin itself tells where the pointer is. SCREENS are left, top, width and height of each.
func TestRealPlace(t *testing.T) {
	if os.Getenv("REMOTE_TEST") == "" {
		t.Skip()
	}
	b, err := dbus.SessionBus()
	if err != nil {
		t.Fatal(err)
	}
	s := make(seen, 1)
	b.Export(s, "/", "test.Seen")
	kwin := func(script string) {
		t.Helper()
		f := filepath.Join(t.TempDir(), "s.js")
		os.WriteFile(f, []byte(script), 0o600)
		var id int32
		if err := b.Object("org.kde.KWin", "/Scripting").Call("org.kde.kwin.Scripting.loadScript", 0, f).Store(&id); err != nil {
			t.Fatal(err)
		}
		o := b.Object("org.kde.KWin", dbus.ObjectPath(fmt.Sprint("/Scripting/Script", id)))
		if err := o.Call("org.kde.kwin.Script.run", 0).Err; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { o.Call("org.kde.kwin.Script.stop", 0) })
	}
	tell := func(what string) [2]float64 {
		t.Helper()
		kwin(fmt.Sprintf(`callDBus(%q, "/", "test.Seen", "At", %s);`, b.Names()[0], what))
		select {
		case p := <-s:
			return p
		case <-time.After(5 * time.Second):
			t.Fatal("KWin does not tell")
		}
		return [2]float64{}
	}
	var l []Screen
	n := int(tell(`""+workspace.screens.length, "0"`)[0])
	for i := range n {
		at := tell(fmt.Sprintf(`""+workspace.screens[%d].geometry.x, ""+workspace.screens[%d].geometry.y`, i, i))
		size := tell(fmt.Sprintf(`""+workspace.screens[%d].geometry.width, ""+workspace.screens[%d].geometry.height`, i, i))
		l = append(l, Screen{at[0], at[1], size[0], size[1]})
	}
	t.Log(l)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	d, err := openPortal(ctx, &kept{}, func() []Screen { return l })
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	w, h := d.Size()
	for _, from := range l { // starts on each
		for _, at := range [][2]float64{{.1, .5}, {.9, .5}, {.5, .9}, {0, 0}, {1, 1}} {
			d.Place(from.X+from.W/2, from.Y+from.H/2)
			time.Sleep(750 * time.Millisecond) // it forgets where that was
			d.Place(at[0]*(w-1), at[1]*(h-1))
			time.Sleep(50 * time.Millisecond)
			x, y := onScreen(l, at[0]*(w-1), at[1]*(h-1))
			if p := tell(`""+workspace.cursorPos.x, ""+workspace.cursorPos.y`); math.Hypot(p[0]-x, p[1]-y) > 2 {
				t.Errorf("%v: at %v, not %v %v", at, p, x, y)
			}
		}
	}
}
