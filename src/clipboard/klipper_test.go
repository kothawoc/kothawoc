package clipboard

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fake struct {
	c    *dbus.Conn
	text string
}

func (f *fake) SetClipboardContents(s string) *dbus.Error {
	f.text = s
	f.c.Emit(object, iface+"."+signal)
	return nil
}
func (f *fake) GetClipboardContents() (string, *dbus.Error) { return f.text, nil }

// The desktop's own bus is never used here.
func TestKlipper(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "conf")
	os.WriteFile(conf, []byte(`<busconfig><type>session</type><listen>unix:path=`+dir+`/bus</listen><auth>EXTERNAL</auth>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+dir+"/bus")
	if err := Set("x"); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	d := exec.Command("dbus-daemon", "--nofork", "--print-address", "--config-file", conf)
	out, _ := d.StdoutPipe()
	if err := d.Start(); err != nil {
		t.Skip(err)
	}
	defer d.Wait()
	defer d.Process.Kill()
	bufio.NewReader(out).ReadString('\n')
	if err := Set("x"); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	changed, done := make(chan bool, 5), make(chan bool)
	go func() { Watch(ctx, func() { changed <- true }); close(done) }()
	time.Sleep(200 * time.Millisecond)

	c, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.ExportWithMap(&fake{c: c}, map[string]string{"SetClipboardContents": "setClipboardContents", "GetClipboardContents": "getClipboardContents"}, object, iface)
	if _, err := c.RequestName(name, 0); err != nil {
		t.Fatal(err)
	}
	if err := Set("grüße\n🍵"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no word of the change")
	}
	if s, err := Get(); err != nil || !strings.HasSuffix(s, "🍵") {
		t.Error(s, err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("goes on")
	}
}
