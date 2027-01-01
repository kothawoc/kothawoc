package xkb

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"personalsync/remote"
)

type none struct{}

func (none) Load() string { return "" }
func (none) Save(string)  {}

// What is typed after the pointer has left has the layout of this computer. With
// REMOTE_TEST it is tried in the desktop where this runs, which must be British.
func TestEdge(t *testing.T) {
	if os.Getenv("REMOTE_TEST") == "" {
		if _, err := exec.LookPath("setxkbmap"); err != nil {
			t.Skip("no setxkbmap")
		}
		x := exec.Command("Xvfb", ":187", "-screen", "0", "800x600x24", "-nolisten", "tcp", "-noreset")
		if err := x.Start(); err != nil {
			t.Skip(err)
		}
		defer x.Wait()
		defer x.Process.Kill()
		t.Setenv("WAYLAND_DISPLAY", "")
		t.Setenv("DISPLAY", ":187")
		for i := 0; exec.Command("setxkbmap", "gb").Run() != nil; i++ {
			if i > 50 {
				t.Fatal("no X server")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	d, err := remote.Open(ctx, none{}, func() []remote.Screen { return []remote.Screen{{W: 1000, H: 700}} })
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if os.Getenv("REMOTE_TEST") != "" {
		go func() { // the user says yes
			time.Sleep(2500 * time.Millisecond)
			d.Code(28, true)
			d.Code(28, false)
		}()
	}
	c, err := remote.OpenCapture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	d.Place(400, 300)
	if err := c.Watch(ctx, []string{remote.SideRight}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	for range 70 {
		d.Move(10, 0)
		time.Sleep(3 * time.Millisecond)
	}
	press := func(codes ...uint16) {
		for _, k := range codes {
			d.Code(k, true)
			time.Sleep(10 * time.Millisecond)
		}
		for i := range codes {
			d.Code(codes[len(codes)-1-i], false)
			time.Sleep(10 * time.Millisecond)
		}
	}
	press(43)
	press(42, 4)
	press(100, 5)
	press(42, 16)
	press(16)
	press(28)
	time.Sleep(300 * time.Millisecond)
	var got []string
	for len(c.Events()) > 0 || len(got) == 0 {
		select {
		case e := <-c.Events():
			if e.Event.Text != "" {
				got = append(got, e.Event.Text)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("nothing comes")
		}
	}
	for quiet := false; !quiet; {
		select {
		case e := <-c.Events():
			if e.Event.Text != "" {
				got = append(got, e.Event.Text)
			}
		case <-time.After(300 * time.Millisecond):
			quiet = true
		}
	}
	if s := strings.Join(got, " "); s != "# £ € Q q" {
		t.Errorf("typed %q", s)
	}
}
