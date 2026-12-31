//go:build pipewire

package screen

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"

	"personalsync/screen/pipewire/pwtest"
)

type options = map[string]dbus.Variant

// desktop is a portal that shows a screen without asking.
type desktop struct {
	c      *dbus.Conn
	dir    string
	node   uint32
	mu     sync.Mutex
	chosen string
}

func (f *desktop) answer(o options, r options) (dbus.ObjectPath, *dbus.Error) {
	h := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/x/" + o["handle_token"].Value().(string))
	time.AfterFunc(20*time.Millisecond, func() { f.c.Emit(h, "org.freedesktop.portal.Request.Response", uint32(0), r) })
	return h, nil
}
func (f *desktop) CreateSession(o options) (dbus.ObjectPath, *dbus.Error) {
	return f.answer(o, options{"session_handle": dbus.MakeVariant("/org/freedesktop/portal/desktop/session/x/" + o["session_handle_token"].Value().(string))})
}
func (f *desktop) SelectSources(s dbus.ObjectPath, o options) (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chosen = fmt.Sprint(o["types"].Value(), o["cursor_mode"].Value(), o["persist_mode"].Value(), o["restore_token"].Value())
	return f.answer(o, options{})
}
func (f *desktop) Start(s dbus.ObjectPath, parent string, o options) (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	type stream struct {
		Node uint32
		P    options
	}
	return f.answer(o, options{"streams": dbus.MakeVariant([]stream{{f.node, options{"size": dbus.MakeVariant([]int32{1, 1})}}}), "restore_token": dbus.MakeVariant("second")})
}
func (f *desktop) OpenPipeWireRemote(s dbus.ObjectPath, o options) (dbus.UnixFD, *dbus.Error) {
	c, err := net.Dial("unix", f.dir+"/pipewire-0")
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	x, _ := c.(*net.UnixConn).File()
	return dbus.UnixFD(x.Fd()), nil
}

type kept struct{ s string }

func (k *kept) Load() string  { return k.s }
func (k *kept) Save(s string) { k.s = s }

// Neither the desktop's own bus nor its PipeWire is used here.
func TestPortal(t *testing.T) {
	for _, rgb := range []bool{false, true} {
		t.Run(fmt.Sprint(rgb), func(t *testing.T) { testPortal(t, rgb) })
	}
}

func testPortal(t *testing.T, rgb bool) {
	dir, err := os.MkdirTemp("", "pw") // the path of a socket has to be short
	ok(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	conf := filepath.Join(dir, "conf")
	ok(t, os.WriteFile(conf, []byte(`<busconfig><type>session</type><listen>unix:path=`+dir+`/bus</listen><auth>EXTERNAL</auth>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600))
	for k, v := range map[string]string{"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + dir + "/bus", "XDG_RUNTIME_DIR": dir, "PIPEWIRE_RUNTIME_DIR": dir, "HOME": dir, "WAYLAND_DISPLAY": "none", "PIPEWIRE_REMOTE": ""} {
		t.Setenv(k, v)
	}
	b := exec.Command("dbus-daemon", "--nofork", "--print-address", "--config-file", conf)
	out, _ := b.StdoutPipe()
	if err := b.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { b.Process.Kill(); b.Wait() })
	bufio.NewReader(out).ReadString('\n')
	pw := exec.Command("pipewire")
	if err := pw.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { pw.Process.Kill(); pw.Wait() })
	for range 100 {
		if _, err := os.Stat(dir + "/pipewire-0"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	c, err := dbus.ConnectSessionBus()
	ok(t, err)
	defer c.Close()
	f := &desktop{c: c, dir: dir}
	const iface, path = "org.freedesktop.portal.ScreenCast", "/org/freedesktop/portal/desktop"
	c.Export(f, path, iface)
	prop.Export(c, path, prop.Map{iface: {"version": {Value: uint32(4)}, "AvailableCursorModes": {Value: uint32(3)}}})
	_, err = c.RequestName("org.freedesktop.portal.Desktop", 0)
	ok(t, err)
	s, err := pwtest.Start(200, 120, rgb)
	ok(t, err)
	f.mu.Lock()
	f.node = s.Node()
	f.mu.Unlock()
	k := &kept{"first"}
	src, err := Open(t.Context(), k)
	ok(t, err)
	f.mu.Lock()
	defer f.mu.Unlock()
	if k.s != "second" || f.chosen != "1 2 2first" {
		t.Error(k.s, f.chosen)
	}
	// This is what a session manager does otherwise. None runs here, as it would
	// take the sound devices of this computer.
	var p Picture
	end := time.Now().Add(10 * time.Second)
	for linked := false; p.W == 0 && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if !linked {
			short, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			o, _ := exec.CommandContext(short, "pw-link", "-o").Output()
			i, _ := exec.CommandContext(short, "pw-link", "-i").Output()
			if len(o) > 0 && len(i) > 0 {
				from, _, _ := strings.Cut(string(o), "\n")
				to, _, _ := strings.Cut(string(i), "\n")
				x, err := exec.CommandContext(short, "pw-link", from, to).CombinedOutput()
				linked = err == nil
				t.Log(from, to, string(x), err)
			}
			cancel()
		}
		var changed bool
		p, changed, err = src.Grab()
		ok(t, err)
		if (p.W != 0) != changed {
			t.Error("changed is wrong")
		}
	}
	if p.W != 200 || p.H != 120 || !p.Valid() {
		t.Fatal("no picture", p.W, p.H)
	}
	for range 10 { // those without anything new do no harm
		if p, _, err = src.Grab(); err != nil {
			t.Fatal(err)
		}
		if x := p.Pix[p.Stride*70+4*150:]; x[0] != 10 || x[1] != 70 || x[2] != 150 {
			t.Fatal(rgb, x[:4])
		}
		time.Sleep(30 * time.Millisecond)
	}
	if rgb { // PipeWire goes away
		pw.Process.Kill()
		for range 100 {
			if _, _, err = src.Grab(); err != nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err == nil {
			t.Error("goes on without PipeWire")
		}
	}
	ok(t, src.Close())
	<-src.Done()
	s.Stop()
}
