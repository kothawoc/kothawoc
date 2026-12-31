package people

import (
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"personalsync/identity"
	"personalsync/person"
	"personalsync/profile"
	"personalsync/store"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func directory(t *testing.T) *Directory {
	p, err := profile.Open(t.TempDir())
	ok(t, err)
	s, err := store.Open(p.Dir, p.ID, store.Options{})
	ok(t, err)
	t.Cleanup(func() { s.Close() })
	return &Directory{Files: s}
}

func key(t *testing.T) ed25519.PrivateKey {
	k, err := person.NewKey()
	ok(t, err)
	return k
}

func TestRecord(t *testing.T) {
	d, k, now := directory(t), key(t), time.Now()
	id, dev := person.Of(k), identity.ID{1}
	if p := d.Get(id); p.ID != id || p.Has(dev) || len(p.Devices()) != 0 {
		t.Error("knows somebody new", p)
	}
	mine, gone := person.Sign(k, dev, false, now), person.Sign(k, dev, true, now.Add(time.Second))
	ok(t, d.Record(mine))
	if !d.Get(id).Has(dev) {
		t.Fatal("not recorded")
	}
	ok(t, d.Record(gone))
	ok(t, d.Record(mine)) // an old one that comes late changes nothing
	if d.Get(id).Has(dev) || len(d.Get(id).Devices()) != 0 {
		t.Error("a removed device came back")
	}
	if l := d.Files.List(Path(id, "devices")); len(l) != 1 || !strings.HasSuffix(l[0].Path, "-gone.txt") {
		t.Error("old statements are kept", l)
	}
	ok(t, d.Record(person.Sign(k, dev, false, now.Add(time.Minute))))
	if !d.Get(id).Has(dev) {
		t.Error("cannot be added again")
	}
}

// Files may come from elsewhere, damaged or in the wrong place.
func TestFilesAreChecked(t *testing.T) {
	d, k, other := directory(t), key(t), key(t)
	id := person.Of(k)
	s := person.Sign(other, identity.ID{2}, false, time.Now()) // about somebody else
	write := func(name, text string) {
		_, err := d.Files.Write(Path(id, name), []byte(text), nil)
		ok(t, err)
	}
	write("devices/x/1-mine.txt", s.String())
	write("devices/x/2-mine.txt", "nonsense")
	write("link.json", `{"trusted":true`)
	if p := d.Get(id); len(p.Statements) != 0 || p.Link.Trusted {
		t.Error("believed it", p)
	}
}

func TestMostDevices(t *testing.T) {
	d, k := directory(t), key(t)
	for i := range mostDevices {
		ok(t, d.Record(person.Sign(k, identity.ID{byte(i + 1)}, false, time.Now())))
	}
	if d.Record(person.Sign(k, identity.ID{200}, false, time.Now())) == nil {
		t.Error("no limit")
	}
	ok(t, d.Record(person.Sign(k, identity.ID{1}, true, time.Now().Add(time.Second)))) // a known one still can
}

func TestLink(t *testing.T) {
	d, id := directory(t), person.Of(key(t))
	ok(t, d.SetLink(id, func(l *Link) { l.Order = []identity.ID{{3}, {1}} }))
	ok(t, d.SetLink(id, func(l *Link) { l.Trusted = true }))
	if l := d.Get(id).Link; !l.Trusted || len(l.Order) != 2 || l.Order[0] != (identity.ID{3}) {
		t.Errorf("%+v", l)
	}
}
