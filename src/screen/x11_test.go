package screen

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// display starts an X server without a screen, for this test only.
func display(t *testing.T) {
	r, w, err := os.Pipe()
	ok(t, err)
	c := exec.Command("Xvfb", "-displayfd", "3", "-screen", "0", "800x600x24", "-nolisten", "tcp")
	c.ExtraFiles = []*os.File{w}
	if c.Start() != nil {
		t.Skip("no Xvfb")
	}
	w.Close()
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	b := make([]byte, 10)
	n, err := io.ReadAtLeast(r, b, 2)
	ok(t, err)
	t.Setenv("DISPLAY", ":"+strings.TrimSpace(string(b[:n])))
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XAUTHORITY", "/dev/null")
}

func TestX(t *testing.T) {
	display(t)
	s, err := Open(t.Context(), nil)
	ok(t, err)
	p, changed, err := s.Grab()
	ok(t, err)
	if p.W != 800 || p.H != 600 || !p.Valid() || !changed {
		t.Fatal(p.W, p.H, changed)
	}
	if s.(*xscreen).mem == nil {
		t.Error("no shared memory")
	}
	if _, changed, _ := s.Grab(); changed {
		t.Error("changed by itself")
	}
	c, err := xgb.NewConn()
	ok(t, err)
	defer c.Close()
	root := xproto.Setup(c).DefaultScreen(c).Root
	id, _ := xproto.NewWindowId(c)
	ok(t, xproto.CreateWindowChecked(c, 0, id, root, 100, 200, 50, 40, 0, xproto.WindowClassInputOutput, 0,
		xproto.CwBackPixel|xproto.CwOverrideRedirect, []uint32{0x3366cc, 1}).Check())
	ok(t, xproto.MapWindowChecked(c, id).Check())
	at := func(x, y int) [3]byte { return [3]byte(p.Pix[y*p.Stride+4*x:]) }
	for _, slow := range []bool{false, true} {
		if slow {
			s.(*xscreen).free()
			ok(t, xproto.ChangeWindowAttributesChecked(c, id, xproto.CwBackPixel, []uint32{0x112233}).Check())
			ok(t, xproto.ClearAreaChecked(c, false, id, 0, 0, 0, 0).Check())
		}
		p, changed, err = s.Grab()
		ok(t, err)
		want := [3]byte{0xcc, 0x66, 0x33}
		if slow {
			want = [3]byte{0x33, 0x22, 0x11}
		}
		if !changed || at(100, 200) != want || at(149, 239) != want || at(150, 240) == want {
			t.Error(slow, changed, at(100, 200), at(150, 240))
		}
	}
	// The pointer is in it.
	ok(t, xproto.WarpPointerChecked(c, 0, root, 0, 0, 0, 0, 120, 220).Check())
	_, changed, err = s.Grab()
	ok(t, err)
	if !changed {
		t.Error("the pointer is not shown")
	}
	ok(t, s.Close())
	<-s.Done()
}
