package notes

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"personalsync/app"
)

type screen struct{ got chan []any }

func (screen) GetCapabilities() ([]string, *dbus.Error) {
	return []string{"body", "body-markup", "actions", "inline-reply"}, nil
}

func (s screen) Notify(from string, replaces uint32, _, title, text string, buttons []string, h map[string]dbus.Variant, stay int32) (uint32, *dbus.Error) {
	s.got <- []any{from, replaces, title, text}
	if len(buttons) > 0 {
		s.got <- []any{buttons, h["urgency"].Value(), stay}
	}
	return 7, nil
}

func (s screen) CloseNotification(id uint32) *dbus.Error {
	s.got <- []any{"closed", id}
	return nil
}

// It runs on a D-Bus of its own, so that nothing shows on the real desktop.
func TestDesktopNotes(t *testing.T) {
	if os.Getenv("OWN_BUS") == "" {
		if _, err := exec.LookPath("dbus-run-session"); err != nil {
			t.Skip(err)
		}
		conf := t.TempDir() + "/bus.conf" // without the services of this system
		os.WriteFile(conf, []byte(`<busconfig><type>session</type><listen>unix:tmpdir=/tmp</listen><policy context="default">
<allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600)
		c := exec.Command("dbus-run-session", "--config-file="+conf, "--", os.Args[0], "-test.run=^TestDesktopNotes$", "-test.v")
		c.Env = append(os.Environ(), "OWN_BUS=1")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	show := Show()
	if err := show(app.Note{Title: "x"}); err == nil {
		t.Error("shown by nobody")
	}
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s := screen{make(chan []any, 9)}
	c.Export(s, "/org/freedesktop/Notifications", "org.freedesktop.Notifications")
	if _, err := c.RequestName("org.freedesktop.Notifications", 0); err != nil {
		t.Fatal(err)
	}
	for i, x := range []struct {
		n    app.Note
		want [4]any
	}{
		{app.Note{From: "phone", Title: "a <b>", Text: "1 < 2"}, [4]any{"phone", uint32(0), "a <b>", "1 &lt; 2"}},
		{app.Note{ID: "held", Title: "x"}, [4]any{"PersonalSync", uint32(0), "x", ""}},
		{app.Note{ID: "held", Title: "y"}, [4]any{"PersonalSync", uint32(7), "y", ""}},
	} {
		if err := show(x.n); err != nil {
			t.Fatal(err)
		}
		if got := [4]any(<-s.got); got != x.want {
			t.Errorf("%d: %v", i, got)
		}
	}
	pressed := make(chan string, 1)
	n := app.Note{ID: "call", Title: "Mum", Urgent: true, Buttons: []app.Button{{Key: "answer", Label: "Answer"}}, Act: func(k string) { pressed <- k }}
	if err := show(n); err != nil {
		t.Fatal(err)
	}
	<-s.got
	if got := fmt.Sprint(<-s.got); got != "[[answer Answer] 2 0]" {
		t.Error(got)
	}
	c.Emit("/org/freedesktop/Notifications", "org.freedesktop.Notifications.ActionInvoked", uint32(7), "answer")
	select {
	case k := <-pressed:
		if k != "answer" {
			t.Error(k)
		}
	case <-time.After(5 * time.Second):
		t.Error("the button does nothing")
	}
	n = app.Note{ID: "chat", Title: "Mum", Text: "Tea?", Reply: func(s string) error { pressed <- s; return nil }}
	if err := show(n); err != nil {
		t.Fatal(err)
	}
	<-s.got
	if got := fmt.Sprint(<-s.got); got != "[[inline-reply Answer] <nil> -1]" {
		t.Error(got)
	}
	c.Emit("/org/freedesktop/Notifications", "org.freedesktop.Notifications.NotificationReplied", uint32(7), "Yes, please")
	select {
	case k := <-pressed:
		if k != "Yes, please" {
			t.Error(k)
		}
	case <-time.After(5 * time.Second):
		t.Error("the answer goes nowhere")
	}
	if err := show(app.Note{ID: "call", Gone: true}); err != nil {
		t.Error(err)
	}
	if got := fmt.Sprint(<-s.got); got != "[closed 7]" {
		t.Error(got)
	}
}
