package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"personalsync/profile"
	"personalsync/vault"
)

func TestStartOver(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		other := newDev(t, "other")
		place := profile.At(t.TempDir())
		keys := memory{}
		p, err := profile.OpenWith(place, profile.Keys{Store: keys, Protect: true})
		ok(t, err)
		d := &dev{t: t, notes: make(chan Note, 20)}
		d.start(p)
		t.Cleanup(func() { d.Stop() })
		ok(t, d.Profile.SetName("mine"))
		pair(d, other)
		other.phase("done")
		ok(t, d.folder.MkdirAll("dir"))
		d.write("dir/file", "text")
		ok(t, d.folder.MkdirAll("secrets"))
		d.write("secrets/x", "password")
		until(t, "synced", func() bool { return other.read("dir/file") == "text" && other.read("secrets/x") == "password" })
		if _, err := profile.StartOver(place); !errors.Is(err, profile.ErrInUse) {
			t.Fatal(err)
		}
		if encrypted {
			_, err := d.NewCode()
			ok(t, err)
			ok(t, d.SetEncrypted(true))
			d.again()
		}
		old := d.Profile.ID
		d.Stop()

		clear(keys)
		open := func() error {
			p, err = profile.OpenWith(place, profile.Keys{Store: keys, Protect: true})
			return err
		}
		if err := open(); !errors.Is(err, vault.ErrLocked) {
			t.Fatal(err)
		}
		aside, err := profile.StartOver(place)
		ok(t, err)
		if _, err := os.Stat(filepath.Join(aside, "vault.json")); err != nil {
			t.Error(err)
		}
		ok(t, open())
		if p.ID == old || !p.Protection().KeyStore || p.Name() != "mine" {
			t.Error("not a new device")
		}
		d.start(p)
		if len(d.state().Devices) != 0 {
			t.Error("still trusts others")
		}
		if got := d.read("dir/file"); (got == "text") == encrypted {
			t.Errorf("encrypted %v: %q", encrypted, got)
		}
		pair(d, other)
		until(t, "linked again", func() bool { return len(d.node.Links()) > 0 })
		until(t, "all there", func() bool { return d.read("dir/file") == "text" && d.read("secrets/x") == "password" })
		if l, _ := d.folder.ReadDir(".conflicts"); len(l) != 0 {
			t.Error("conflicts", l)
		}
		other.Stop()
		d.Stop()
	}
}
