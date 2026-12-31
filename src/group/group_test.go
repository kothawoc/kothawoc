package group

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"personalsync/identity"
	"personalsync/people"
	"personalsync/profile"
	"personalsync/store"
)

type dev struct {
	*Group
	t *testing.T
}

func newDev(t *testing.T, name string) *dev {
	t.Helper()
	p, err := profile.Open(t.TempDir())
	ok(t, err)
	ok(t, p.SetName(name))
	s, err := store.Open(p.Dir, p.ID, store.Options{})
	ok(t, err)
	t.Cleanup(func() { s.Close() })
	return &dev{&Group{Files: s, Profile: p, Log: slog.New(slog.DiscardHandler), People: &people.Directory{Files: s}}, t}
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (d *dev) id() identity.ID { return d.Profile.ID }

func pair(a, b *dev) {
	a.t.Helper()
	ok(a.t, a.Add(b.id(), b.Profile.Name()))
	ok(a.t, b.Add(a.id(), a.Profile.Name()))
}

// exchange copies statements between devices that trust each other, until all is quiet.
func exchange(t *testing.T, devs ...*dev) {
	t.Helper()
	for range 6 {
		for _, a := range devs {
			for _, b := range devs {
				if a == b || !a.Profile.Trusted(b.id()) || !b.Profile.Trusted(a.id()) {
					continue
				}
				_, list := b.Files.Since(store.Cursor{})
				for _, c := range list {
					_, err := a.Files.Apply(t.Context(), c.Record, func(_ context.Context, r store.Record, _ int64) (io.ReadCloser, error) {
						return b.Files.OpenContent(r.Path, r.Hash)
					})
					ok(t, err)
				}
			}
			ok(t, a.Apply())
		}
	}
}

func (d *dev) trusts() string {
	peers, err := d.Profile.Peers()
	ok(d.t, err)
	var l []string
	for _, p := range peers {
		l = append(l, p.Name)
	}
	slices.Sort(l)
	return strings.Join(l, " ")
}

func expect(t *testing.T, d *dev, want string) {
	t.Helper()
	if got := d.trusts(); got != want {
		t.Errorf("%s trusts %q, want %q", d.Profile.Name(), got, want)
	}
}

func TestIntroductions(t *testing.T) {
	desk, phone, pi, lap := newDev(t, "desk"), newDev(t, "phone"), newDev(t, "pi"), newDev(t, "laptop")
	pair(desk, phone)
	pair(desk, pi)
	exchange(t, desk, phone, pi)
	pair(phone, lap) // while the pi is off
	exchange(t, desk, phone, lap)
	exchange(t, desk, pi) // from the desktop
	exchange(t, desk, phone, pi, lap)
	expect(t, desk, "laptop phone pi")
	expect(t, phone, "desk laptop pi")
	expect(t, pi, "desk laptop phone")
	expect(t, lap, "desk phone pi")

	// Lost phone. It introduced the laptop, which stays.
	ok(t, desk.Remove(phone.id()))
	exchange(t, desk, pi, lap)
	expect(t, pi, "desk laptop")
	expect(t, lap, "desk pi")
	// Nor does it get back in by itself, or by someone it introduces.
	ok(t, phone.say(Statement{Device: phone.id(), Name: "phone", Time: time.Now().Add(time.Hour)}))
	evil := newDev(t, "evil")
	pair(phone, evil)
	exchange(t, desk, phone, pi, lap, evil)
	expect(t, desk, "laptop pi")
	expect(t, pi, "desk laptop")
	newer := newDev(t, "new") // only sees statements of trusted devices
	pair(pi, newer)
	exchange(t, desk, pi, lap, newer)
	expect(t, newer, "desk laptop pi")
	expect(t, desk, "laptop new pi")

	// Paired again on purpose. This joins the two groups, so evil comes along.
	// Both users are asked about that when pairing.
	pair(lap, phone)
	exchange(t, desk, pi, lap, newer, phone)
	expect(t, desk, "evil laptop new phone pi")
	if phone.Removed() {
		t.Error("still counts as removed")
	}
}

// Pairing something else on a device that has not heard of a removal must not
// bring the removed device back.
func TestRemovalIsNotOutranked(t *testing.T) {
	desk, phone, lap, pi := newDev(t, "desk"), newDev(t, "phone"), newDev(t, "laptop"), newDev(t, "pi")
	pair(desk, phone)
	pair(desk, lap)
	exchange(t, desk, phone, lap)
	ok(t, desk.Remove(phone.id())) // the laptop is off
	time.Sleep(5 * time.Millisecond)
	pair(lap, pi)
	exchange(t, lap, pi)
	expect(t, pi, "desk laptop phone") // cannot know yet
	exchange(t, desk, lap, pi)
	expect(t, desk, "laptop pi")
	expect(t, lap, "desk pi")
	expect(t, pi, "desk laptop")
}

func TestForgedStatements(t *testing.T) {
	a, b, eve := newDev(t, "a"), newDev(t, "b"), newDev(t, "eve")
	pair(a, b)
	s := Statement{Device: eve.id(), Name: "eve", Time: time.Now(), By: b.id()}
	forged, err := sign(eve.Profile.Key, s) // claims to be by b
	ok(t, err)
	_, err = a.Files.Write(name(s), forged, nil)
	ok(t, err)
	s.By = eve.id() // honest, but not trusted
	own, err := sign(eve.Profile.Key, s)
	ok(t, err)
	_, err = a.Files.Write(name(s), own, nil)
	ok(t, err)
	ok(t, a.Apply())
	expect(t, a, "b")
}

func TestSameName(t *testing.T) {
	a, b, c := newDev(t, "a"), newDev(t, "debian"), newDev(t, "debian")
	pair(a, b)
	pair(a, c)
	expect(t, a, "debian debian 2")
}
