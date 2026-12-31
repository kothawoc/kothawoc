package media

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"

	"personalsync/app"
)

type tape struct{ did chan string }

func (t tape) PlayPause() *dbus.Error { t.did <- "play"; return nil }
func (t tape) Next() *dbus.Error      { t.did <- "next"; return nil }

func (t tape) SetPosition(track dbus.ObjectPath, us int64) *dbus.Error {
	t.did <- fmt.Sprint(track, " ", us)
	return nil
}
func (t tape) By(us int64) *dbus.Error { t.did <- fmt.Sprint("by ", us); return nil }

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
	c.ExportWithMap(tp, map[string]string{"By": "Seek"}, path, player)
	props, err := prop.Export(c, path, prop.Map{
		root: {"Identity": {Value: "Tape", Emit: prop.EmitTrue}},
		player: {
			"PlaybackStatus": {Value: "Playing", Emit: prop.EmitTrue},
			"CanSeek":        {Value: true, Emit: prop.EmitTrue},
			"Position":       {Value: int64(60e6), Emit: prop.EmitFalse},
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
	file := t.TempDir() + "/a cover.png"
	os.WriteFile(file, []byte("picture"), 0o600)
	plain := props.GetMust(player, "Metadata").(map[string]dbus.Variant)
	for _, x := range [][2]string{{"file://" + strings.ReplaceAll(file, " ", "%20"), "cGljdHVyZQ=="}, {"https://example.org/x.png", ""}, {"data:image/png;base64,AAAA", "AAAA"}, {"file:///dev/zero", ""}} {
		m := maps.Clone(plain)
		m["mpris:artUrl"] = dbus.MakeVariant(x[0])
		props.SetMust(player, "Metadata", m)
		want.Art = x[1]
		next(want)
	}
	want.Art = ""
	props.SetMust(player, "Metadata", plain)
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
	song := map[string]dbus.Variant{"xesam:title": dbus.MakeVariant("Long"), "xesam:artist": dbus.MakeVariant([]string{"A", "B"}), "mpris:length": dbus.MakeVariant(int64(200e6)), "mpris:trackid": dbus.MakeVariant(dbus.ObjectPath("/song/7"))}
	props.SetMust(player, "Metadata", song)
	want = app.Player{ID: "tape", Name: "Tape", Title: "Long", Artist: "A, B", CanNext: true, Volume: 80, CanSeek: true, Position: 60, Length: 200}
	next(want)
	jump := func(want string) {
		t.Helper()
		if err := Do("tape", "seek", 90); err != nil {
			t.Fatal(err)
		}
		if s := <-tp.did; s != want {
			t.Error(s)
		}
	}
	jump("/song/7 90000000")
	song["mpris:trackid"] = dbus.MakeVariant("7") // as some have it
	props.SetMust(player, "Metadata", song)
	jump("by 30000000")
	if err := Do("disc", "play", 0); err == nil || err.Error() != "that player is gone" {
		t.Error(err)
	}
	c.Close()
	next()
}
