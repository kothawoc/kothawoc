package media

import (
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"

	"personalsync/app"
)

type tape struct{ did chan string }

func (t tape) PlayPause() *dbus.Error { t.did <- "play"; return nil }
func (t tape) Next() *dbus.Error      { t.did <- "next"; return nil }

// It runs on a D-Bus of its own, away from the players of the real desktop.
func TestPlayers(t *testing.T) {
	if os.Getenv("OWN_BUS") == "" {
		if _, err := exec.LookPath("dbus-run-session"); err != nil {
			t.Skip(err)
		}
		conf := t.TempDir() + "/bus.conf"
		os.WriteFile(conf, []byte(`<busconfig><type>session</type><listen>unix:tmpdir=/tmp</listen><policy context="default">
<allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600)
		c := exec.Command("dbus-run-session", "--config-file="+conf, "--", os.Args[0], "-test.run=^TestPlayers$", "-test.v")
		c.Env = append(os.Environ(), "OWN_BUS=1")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	got := make(chan []app.Player, 20)
	go Watch(t.Context(), func(l []app.Player) { got <- l })
	next := func(want ...app.Player) {
		t.Helper()
		var last []app.Player
		end := time.After(5 * time.Second)
		for {
			select {
			case last = <-got:
				if len(last) == len(want) && (len(want) == 0 || reflect.DeepEqual(last, want)) {
					return
				}
			case <-end:
				t.Fatalf("%+v, not %+v", last, want)
			}
		}
	}
	next()

	c, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	tp := tape{make(chan string, 9)}
	c.Export(tp, path, player)
	props, err := prop.Export(c, path, prop.Map{
		root: {"Identity": {Value: "Tape", Emit: prop.EmitTrue}},
		player: {
			"PlaybackStatus": {Value: "Playing", Emit: prop.EmitTrue},
			"CanGoNext":      {Value: true, Emit: prop.EmitTrue},
			"Volume":         {Value: 0.5, Writable: true, Emit: prop.EmitTrue},
			"Metadata":       {Value: map[string]dbus.Variant{"xesam:title": dbus.MakeVariant("Song"), "xesam:artist": dbus.MakeVariant([]string{"A", "B"})}, Emit: prop.EmitTrue},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	c.RequestName(prefix+"tape", 0)
	c.RequestName(proxies, 0)
	c.RequestName(prefix+"kdeconnect.mpris_000001", 0) // that of another device
	want := app.Player{ID: "tape", Name: "Tape", Title: "Song", Artist: "A, B", Playing: true, CanNext: true, Volume: 50}
	next(want)
	props.SetMust(player, "PlaybackStatus", "Paused")
	want.Playing = false
	next(want)
	for _, a := range []string{"play", "next"} {
		if err := Do("tape", a, 0); err != nil {
			t.Fatal(err)
		}
		if s := <-tp.did; s != a {
			t.Error(s)
		}
	}
	if err := Do("tape", "volume", 80); err != nil {
		t.Fatal(err)
	}
	want.Volume = 80
	next(want)
	if err := Do("disc", "play", 0); err == nil || err.Error() != "that player is gone" {
		t.Error(err)
	}
	c.Close()
	next()
}
