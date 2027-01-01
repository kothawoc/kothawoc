package remote

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

type options = map[string]dbus.Variant

// fake is a portal that never asks.
type fake struct {
	c      *dbus.Conn
	mu     sync.Mutex
	log    []string
	refuse uint32
}

const sessionPath = "/org/freedesktop/portal/desktop/session/x/"

func (f *fake) add(s string, a ...any) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, fmt.Sprintf(s, a...))
	return nil
}

func (f *fake) all() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.log, "; ")
}

func (f *fake) answer(o options, code uint32, r options) (dbus.ObjectPath, *dbus.Error) {
	h := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/x/" + o["handle_token"].Value().(string))
	time.AfterFunc(20*time.Millisecond, func() { f.c.Emit(h, "org.freedesktop.portal.Request.Response", code, r) })
	return h, nil
}

func (f *fake) CreateSession(o options) (dbus.ObjectPath, *dbus.Error) {
	return f.answer(o, 0, options{"session_handle": dbus.MakeVariant(string(sessionPath) + o["session_handle_token"].Value().(string))})
}
func (f *fake) SelectDevices(s dbus.ObjectPath, o options) (dbus.ObjectPath, *dbus.Error) {
	f.add("select %v %v %v", o["types"].Value(), o["persist_mode"].Value(), o["restore_token"].Value())
	return f.answer(o, 0, options{})
}
func (f *fake) Start(s dbus.ObjectPath, parent string, o options) (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	code := f.refuse
	f.mu.Unlock()
	return f.answer(o, code, options{"devices": dbus.MakeVariant(uint32(3)), "restore_token": dbus.MakeVariant("second")})
}
func (f *fake) NotifyPointerMotion(s dbus.ObjectPath, o options, x, y float64) *dbus.Error {
	return f.add("move %g %g", x, y)
}
func (f *fake) NotifyPointerButton(s dbus.ObjectPath, o options, b int32, d uint32) *dbus.Error {
	return f.add("button %d %d", b, d)
}
func (f *fake) NotifyPointerAxis(s dbus.ObjectPath, o options, x, y float64) *dbus.Error {
	return f.add("scroll %g %g", x, y)
}
func (f *fake) NotifyKeyboardKeysym(s dbus.ObjectPath, o options, k int32, d uint32) *dbus.Error {
	return f.add("sym %x %d", k, d)
}
func (f *fake) NotifyKeyboardKeycode(s dbus.ObjectPath, o options, k int32, d uint32) *dbus.Error {
	return f.add("code %d %d", k, d)
}

type kept struct{ s string }

func (k *kept) Load() string  { return k.s }
func (k *kept) Save(s string) { k.s = s }

// The desktop's own bus is never used here.
func TestPortal(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "conf")
	os.WriteFile(conf, []byte(`<busconfig><type>session</type><listen>unix:path=`+dir+`/bus</listen><auth>EXTERNAL</auth>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+dir+"/bus")
	t.Setenv("WAYLAND_DISPLAY", "none")
	b := exec.Command("dbus-daemon", "--nofork", "--print-address", "--config-file", conf)
	out, _ := b.StdoutPipe()
	if err := b.Start(); err != nil {
		t.Skip(err)
	}
	defer b.Wait()
	defer b.Process.Kill()
	bufio.NewReader(out).ReadString('\n')
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	k := &kept{"first"}
	if _, err := Open(ctx, k, nil); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	f := &fake{c: c}
	const iface = "org.freedesktop.portal.RemoteDesktop"
	c.Export(f, portalPath, iface)
	prop.Export(c, portalPath, prop.Map{iface: {"version": {Value: uint32(2)}}})
	if _, err := c.RequestName(portalName, 0); err != nil {
		t.Fatal(err)
	}
	d, err := Open(ctx, k, nil)
	if err != nil {
		t.Fatal(err)
	}
	if k.s != "second" {
		t.Error(k.s)
	}
	h := NewHand(d)
	for _, e := range []Event{{Move: []float64{1.5, -2}}, {Scroll: []float64{0, 9}}, {Button: "left"}, {Text: "\u20ac"}, {Key: "play"}, {Place: []float64{0, 0}}, {Place: []float64{1, 1}}, {Move: []float64{-3, 0}}, {Place: []float64{1, 1}}} {
		if err := h.Do(e); err != nil {
			t.Error(err)
		}
	}
	if got := f.all(); got != "select 3 2 first; move 1.5 -2; scroll 0 9; button 272 1; button 272 0; sym 20ac 1; sym 20ac 0; code 164 1; code 164 0; move 60000 50000; move -60 -60; move -1859 -1019; move 1919 1079; move -3 0; move 60000 50000; move -60 -60; move 60 60" {
		t.Error(got)
	}
	c.Emit(d.(*portal).path, "org.freedesktop.portal.Session.Closed", options{})
	select {
	case <-d.Done():
	case <-time.After(5 * time.Second):
		t.Error("goes on")
	}
	h.Close()
	f.mu.Lock()
	f.refuse = 1
	f.mu.Unlock()
	if _, err := Open(ctx, k, nil); !errors.Is(err, ErrRefused) {
		t.Error(err)
	}
}

func TestFlips(t *testing.T) {
	for s, want := range map[string]bool{"KWin version: 6.3.6\nQt": true, "x\nKWin version: 5.27.1": true, "KWin version: 6.8.4": true, "KWin version: 6.9.0": false, "KWin version: 7.0": false, "": false, "KWin version: ?": false} {
		if flipsVersion(s) != want {
			t.Error(s)
		}
	}
}
