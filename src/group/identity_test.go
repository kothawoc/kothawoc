package group

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"personalsync/identity"
	"personalsync/people"
	"personalsync/person"
	"personalsync/profile"
)

func (d *dev) settle() { ok(d.t, errors.Join(d.Apply(), d.keepCard())) }

func three(t *testing.T) (desk, phone, pi *dev) {
	desk, phone, pi = newDev(t, "desk"), newDev(t, "phone"), newDev(t, "pi")
	pair(desk, phone)
	pair(desk, pi)
	exchange(t, desk, phone, pi)
	ok(t, desk.Create("Anna"))
	exchange(t, desk, phone, pi)
	for _, d := range []*dev{desk, phone, pi} {
		d.settle()
		if !d.Certified() || d.Claim() == "" {
			t.Fatal(d.Profile.Name(), "is not part of the identity")
		}
	}
	return
}

func TestIdentity(t *testing.T) {
	desk, phone, pi := three(t)
	me, _ := desk.Person()
	for _, d := range []*dev{phone, pi} {
		if id, _ := d.Person(); id != me || d.HasKey() {
			t.Error(d.Profile.Name(), id)
		}
		if err := d.Remove(desk.id()); !errors.Is(err, ErrNoKey) {
			t.Error("removed without the key:", err)
		}
	}
	if err := desk.Create("Again"); err == nil {
		t.Error("two identities")
	}

	// A device without the key adds one: nobody else accepts it until that is confirmed.
	lap := newDev(t, "laptop")
	pair(phone, lap)
	exchange(t, desk, phone, pi, lap)
	expect(t, phone, "desk laptop pi")
	expect(t, desk, "phone pi")
	expect(t, pi, "desk phone")
	if len(phone.Requests()) != 0 {
		t.Error("asks where nothing can be done")
	}
	r := desk.Requests()
	if len(r) != 1 || r[0].Name != "laptop" || r[0].By != phone.id() || r[0].Remove {
		t.Fatal(r)
	}
	ok(t, desk.Answer(lap.id(), true))
	exchange(t, desk, phone, pi, lap)
	expect(t, desk, "laptop phone pi")
	expect(t, pi, "desk laptop phone")
	expect(t, lap, "desk phone pi")
	if len(desk.Requests()) != 0 || !lap.Certified() {
		t.Error("not settled")
	}

	// Refused: it is gone from the one that added it too, and does not ask again.
	evil := newDev(t, "evil")
	pair(phone, evil)
	exchange(t, desk, phone, pi, lap, evil)
	ok(t, desk.Answer(evil.id(), false))
	exchange(t, desk, phone, pi, lap)
	expect(t, phone, "desk laptop pi")
	if len(desk.Requests()) != 0 || !phone.Gone(evil.id()) {
		t.Error("still there")
	}

	// A lost phone.
	ok(t, desk.Remove(phone.id()))
	exchange(t, desk, pi, lap)
	expect(t, pi, "desk laptop")
	ok(t, phone.say(Statement{Device: phone.id(), Name: "phone", Time: time.Now().Add(time.Hour)}))
	exchange(t, phone, evil)
	expect(t, desk, "laptop pi")
	// It can be paired again on purpose, by a device with the key.
	pair(desk, phone)
	exchange(t, desk, pi, lap, phone)
	expect(t, pi, "desk laptop phone")
}

// What a stolen device writes into the synced files must not change who counts.
func TestStolenDevice(t *testing.T) {
	desk, phone, pi := three(t)
	me, _ := desk.Person()
	evil := newDev(t, "evil")
	k, _ := person.NewKey()
	early := time.Unix(1, 0)
	for _, s := range []person.Statement{ // an identity of its own, that looks older
		person.Sign(k, pi.id(), false, early), person.Sign(k, evil.id(), false, early), person.Sign(k, desk.id(), true, time.Now()),
	} {
		ok(t, phone.People.Record(s))
	}
	forged := person.Sign(k, evil.id(), false, time.Now())
	_, err := phone.Files.Write(people.Path(me, "devices/"+strings.TrimSuffix(evil.id().Onion(), ".onion")+"/1-mine.txt"), []byte(forged.String()), nil)
	ok(t, err)
	ok(t, phone.say(Statement{Device: desk.id(), Removed: true, Time: time.Now().Add(time.Hour)}))
	exchange(t, desk, phone, pi)
	desk.settle()
	pi.settle()
	for _, d := range []*dev{desk, pi} {
		if id, _ := d.Person(); id != me || d.Removed() {
			t.Error(d.Profile.Name(), "changed its mind")
		}
	}
	expect(t, desk, "phone pi")
	expect(t, pi, "desk phone")
	if err := pi.Give(k); err == nil {
		t.Error("took the key of somebody else")
	}
}

func TestKeyOnSeveralDevices(t *testing.T) {
	desk, phone, pi := three(t)
	yes := func(identity.ID) error { return nil }
	if desk.Drop(yes) == nil {
		t.Error("nobody has the key now")
	}
	k, err := desk.Key()
	ok(t, err)
	ok(t, phone.Give(k))
	exchange(t, desk, phone, pi)
	if len(desk.Holders()) != 2 {
		t.Error(desk.Holders())
	}
	// The file may be old.
	if desk.Drop(func(identity.ID) error { return errors.New("not here") }) == nil || !desk.HasKey() {
		t.Error("the last one is gone")
	}
	// Both at the same time.
	err = desk.Drop(func(identity.ID) error {
		if desk.Keeps() {
			t.Error("says that it keeps it")
		}
		return phone.Drop(func(identity.ID) error {
			if desk.Keeps() {
				return nil
			}
			return errors.New("not here")
		})
	})
	if err == nil || !desk.Keeps() || !phone.Keeps() {
		t.Error(err)
	}
	ok(t, desk.Drop(yes))
	if desk.HasKey() {
		t.Error("still there")
	}
	ok(t, phone.Remove(pi.id()))
	exchange(t, desk, phone)
	expect(t, desk, "phone")

	// All lost, and only the paper is left.
	code, err := person.ParseCode(person.Code(k))
	ok(t, err)
	fresh := newDev(t, "new")
	ok(t, fresh.Give(code))
	me, _ := phone.Person()
	if id, _ := fresh.Person(); id != me || !fresh.Certified() {
		t.Error("not the same person")
	}
}

// Two devices that each got an identity before they were paired.
func TestTwoIdentities(t *testing.T) {
	desk, phone := newDev(t, "desk"), newDev(t, "phone")
	ok(t, desk.Create("Anna"))
	ok(t, phone.Create("Anna's phone"))
	pair(desk, phone)
	exchange(t, desk, phone)
	theirs, _ := desk.Person()
	if o, ok := phone.Other(); !ok || o != theirs {
		t.Fatal("not noticed")
	}
	ok(t, phone.Leave())
	exchange(t, desk, phone)
	if id, _ := phone.Person(); id != theirs || !phone.Certified() || phone.HasKey() {
		t.Error("did not join")
	}
	if _, ok := phone.Other(); ok {
		t.Error("still two")
	}
	expect(t, desk, "phone")
	expect(t, phone, "desk")
}

func TestCard(t *testing.T) {
	desk, phone, pi := three(t)
	read := func(d *dev) string {
		b, _, err := d.Files.Read(CardPath)
		ok(t, err)
		return string(b)
	}
	first := read(desk)
	if read(phone) != first || !strings.Contains(first, "FN:Anna") || strings.Count(first, "KEY;") != 3 || !strings.Contains(first, "X-NAME=phone") {
		t.Errorf("%s\non the phone:\n%s", first, read(phone))
	}
	ok(t, phone.SetOrder(desk.Order()[1:]))
	want := phone.Order()
	exchange(t, desk, phone, pi)
	desk.settle()
	if read(desk) != read(phone) || desk.Order()[0] != want[0] {
		t.Error("another order")
	}

	// Another program adds something, and damages the rest.
	good := read(desk)
	bad := strings.Replace(good, "FN:Anna", "FN:Anna B.\r\nTEL:+123", 1)
	bad = bad[:strings.Index(bad, "KEY;")] + bad[strings.Index(bad, "UID"):]
	_, err := desk.Files.Write(CardPath, []byte(bad), nil)
	ok(t, err)
	desk.settle()
	got := read(desk)
	if strings.Count(got, "KEY;") != 3 || !strings.Contains(got, "TEL:+123") || !strings.Contains(got, "FN:Anna B.") {
		t.Error(got)
	}
	// Or deletes it.
	ok(t, desk.Files.Remove(CardPath, nil))
	desk.settle()
	if got := read(desk); !strings.Contains(got, "FN:Anna B.") || strings.Count(got, "KEY;") != 3 {
		t.Error(got)
	}
}

// The key is one of the secrets that a key store protects.
func TestKeyIsProtected(t *testing.T) {
	d := newDev(t, "desk")
	_, err := d.Profile.NewCode(nil)
	ok(t, err)
	ok(t, d.Create("Anna"))
	k, err := d.Key()
	ok(t, err)
	plain, err := profile.EncodeKey(k)
	ok(t, err)
	raw := readRaw(t, d.Profile.Dir+"/"+keyFile)
	if bytes.Contains(raw, []byte("PRIVATE KEY")) || bytes.Equal(raw, plain) {
		t.Error("readable on the disk")
	}
}

func readRaw(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	ok(t, err)
	return b
}
