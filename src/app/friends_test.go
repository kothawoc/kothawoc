package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/people"
	"personalsync/person"
	"personalsync/transport/tcp"
)

// somebody is a person with one device.
func somebody(t *testing.T, name string) *dev {
	d := newDev(t, strings.ToLower(name)+"-laptop")
	_, err := d.Call(Request{Do: "me.create", Name: name})
	ok(t, err)
	until(t, "card", func() bool { return d.state().Me.Name == name })
	return d
}

func (d *dev) me() person.ID { id, _ := d.group.Person(); return id }

func (d *dev) friend(t *testing.T, name string) Friend {
	t.Helper()
	l := d.state().People
	i := slices.IndexFunc(l, func(f Friend) bool { return f.Name == name })
	if i < 0 {
		t.Fatalf("%s does not know %s", d.Profile.Name(), name)
	}
	return l[i]
}

// meet connects two people by a code.
func meet(show, read *dev) {
	t := show.t
	t.Helper()
	ok(t, show.ShowCode(true))
	ok(t, read.ReadCode(show.state().Pair.Code, true))
	for _, d := range []*dev{read, show} {
		if s := d.phase("ask"); !s.Friend {
			t.Error("not shown as a person", s)
		}
	}
	ok(t, read.AnswerPairing(true))
	ok(t, show.AnswerPairing(true))
	show.phase("done")
	read.phase("done")
	show.CancelPairing()
	read.CancelPairing()
}

func befriended(t *testing.T, a, b *dev) {
	t.Helper()
	meet(a, b)
	until(t, "linked", func() bool { return len(a.node.Friends()) > 0 && len(b.node.Friends()) > 0 })
}

func TestFriend(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	for d, name := range map[*dev]string{anna: "Ben", ben: "Anna"} {
		f := d.friend(t, name)
		if !f.Trusted || !f.Linked || !f.Met || len(f.Devices) != 1 || f.Devices[0].Name != strings.ToLower(name)+"-laptop" {
			t.Errorf("%+v", f)
		}
		if s := d.state(); len(s.Devices) != 0 || len(d.node.Links()) != 0 {
			t.Error("a friend is taken for an own device")
		}
	}
	// A new name arrives; a name that the other user gave stays.
	_, err := anna.Call(Request{Do: "me.rename", Name: "Anna B."})
	ok(t, err)
	until(t, "renamed", func() bool { return ben.state().People[0].Name == "Anna B." })
	c := ben.contacts()[anna.me()]
	b, _, err := ben.files.Read(c.path)
	ok(t, err)
	_, err = ben.files.Write(c.path, []byte(strings.Replace(string(b), "Anna B.", "Annie", 1)), nil)
	ok(t, err)
	time.Sleep(1100 * time.Millisecond)
	_, err = anna.Call(Request{Do: "me.rename", Name: "Mrs B."})
	ok(t, err)
	until(t, "sent", func() bool {
		b, _, _ := ben.files.Read("people/" + anna.me().String() + "/" + lastCard)
		return strings.Contains(string(b), "Mrs B.")
	})
	if n := ben.state().People[0].Name; n != "Annie" {
		t.Error("the user's own name for her is gone:", n)
	}

	// Taking the tick away ends the link, and she cannot come back.
	_, err = ben.Call(Request{Do: "person.trust", ID: anna.me().String()})
	ok(t, err)
	until(t, "ended", func() bool { return len(anna.node.Friends()) == 0 && len(ben.node.Friends()) == 0 })
	if dialTo(anna, ben) == nil || dialTo(ben, anna) == nil {
		t.Error("connected with one tick")
	}
	_, err = ben.Call(Request{Do: "person.trust", ID: anna.me().String(), Yes: true})
	ok(t, err)
	ok(t, dialTo(anna, ben))
	// So does deleting the contact.
	ok(t, ben.files.Remove(c.path, nil))
	until(t, "ended again", func() bool { return len(ben.node.Friends()) == 0 })
	if dialTo(anna, ben) == nil {
		t.Error("still let in")
	}
}

// Every service of the user's own devices has to refuse a friend, also those that
// will be added later.
func TestFriendMayNotUseServices(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	p := anna.Profile
	ok(t, anna.Stop())
	anna.hand = &desk{done: make(chan struct{})} // it can be controlled, and so on
	anna.media, anna.run = func(string, string, int) error { return nil }, func(string) error { return nil }
	anna.calls, anna.text = func(string, string) error { return nil }, func(string, string) error { return nil }
	anna.battery, anna.ring = func() *Battery { return &Battery{} }, func(bool, string) error { return nil }
	anna.start(p)
	befriended(t, anna, ben)
	var l *link.Link
	for _, x := range ben.node.Friends() {
		l = x
	}
	if len(anna.node.Services) < 20 {
		t.Error("not all services are there:", len(anna.node.Services))
	}
	for name := range anna.node.Services {
		if anna.node.FriendServices[name] != nil {
			continue
		}
		if ch, err := l.Open(name, []byte("{}")); !errors.Is(err, link.ErrRefused) {
			t.Error("a friend may use", name, err)
			if err == nil {
				ch.Close()
			}
		}
	}
	// This list is to be changed on purpose only.
	var open []string
	for name := range anna.node.FriendServices {
		open = append(open, name)
	}
	slices.Sort(open)
	if got := strings.Join(open, " "); got != "card@personalsync.v1 control@personalsync.v1 conversation@personalsync.v1 direct@personalsync.v1 groups@personalsync.v1 lan@personalsync.v1 mail@personalsync.v1 newest-posts@personalsync.v1 posts@personalsync.v1 request@personalsync.v1 screen@personalsync.v1 shared@personalsync.v1 sound@personalsync.v1" {
		t.Error("friends may use:", got)
	}
	if ben.state().People[0].Name != "Anna" || strings.Contains(anna.trusts(), "ben") {
		t.Error("mixed up")
	}
}

func TestFriendCodes(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	ok(t, anna.ShowCode(true))
	code := anna.state().Pair.Code
	if ben.ReadCode(code, false) == nil {
		t.Error("a friend's code was taken for an own device's")
	}
	// Even a program that ignores that gets nowhere.
	forged := strings.Replace(code, "FRIEND1", "1", 1)
	ok(t, ben.ReadCode(forged, false))
	ben.phase("failed")
	if anna.trusts() != "" || ben.trusts() != "" {
		t.Error("became an own device")
	}
	ok(t, anna.ShowCode(false))
	if ben.ReadCode(anna.state().Pair.Code, true) == nil {
		t.Error("an own device's code was taken for a friend's")
	}
	// Declined.
	ok(t, anna.ShowCode(true))
	ok(t, ben.ReadCode(anna.state().Pair.Code, true))
	ben.phase("ask")
	anna.phase("ask")
	ok(t, ben.AnswerPairing(true))
	ok(t, anna.AnswerPairing(false))
	ben.phase("failed")
	anna.phase("failed")
	if len(anna.state().People)+len(ben.state().People) != 0 {
		t.Error("kept a card")
	}
	none := newDev(t, "none")
	if err := none.ShowCode(true); !errors.Is(err, errNoCard) {
		t.Error(err)
	}
}

// A second device of a friend, that has not been heard of, may come in as well.
func TestNewDeviceOfFriend(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	for _, l := range append(anna.node.Friends(), ben.node.Friends()...) {
		l.Close()
	}
	until(t, "gone", func() bool { return len(anna.node.Friends())+len(ben.node.Friends()) == 0 })
	phone := newDev(t, "anna-phone")
	pair(anna, phone)
	until(t, "confirmed", func() bool { return phone.state().Me.Confirmed && len(phone.state().People) == 1 })
	if s := phone.state(); s.Me.HasKey || s.Me.Name != "Anna" || !s.People[0].Trusted {
		t.Errorf("%+v", s.Me)
	}
	ok(t, dialTo(phone, ben))
	until(t, "two devices", func() bool { return len(ben.friend(t, "Anna").Devices) == 2 })

	// It is lost. Ben hears of that over the link that there is.
	ok(t, dialTo(anna, ben))
	_, err := anna.Call(Request{Do: "device.remove", ID: phone.id()})
	ok(t, err)
	until(t, "removed", func() bool { return len(ben.friend(t, "Anna").Devices) == 1 })
	until(t, "link ended", func() bool { return len(phone.node.Friends()) == 0 })
	if dialTo(phone, ben) == nil {
		t.Error("the lost phone is let in")
	}
}

func TestStrangerWithClaim(t *testing.T) {
	anna, ben, eve := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Eve")
	befriended(t, anna, ben)
	befriended(t, eve, ben)
	// Eve says that Anna's device is hers, and shows Anna's statement as her own.
	k, err := eve.group.Key()
	ok(t, err)
	var id identity.ID = anna.Profile.ID
	s := person.Sign(k, id, false, time.Now().Add(time.Hour))
	if ben.App.record(s) == nil {
		t.Error("took over a device")
	}
	if ben.vouched(eve.Profile.ID, anna.group.Claim()) || ben.vouched(identity.ID{9}, s.String()) {
		t.Error("let in with somebody else's statement")
	}
	if who, _ := ben.friendOf(id); who != anna.me() {
		t.Error("taken for Eve")
	}
	m, err := anna.myCard(true)
	ok(t, err)
	if ben.takeCard(eve.Profile.ID, m) == nil {
		t.Error("took Anna's card from Eve")
	}
	bad := person.Sign(k, ben.Profile.ID, false, time.Now())
	if ben.App.record(bad) == nil {
		t.Error("Ben's own device is not Eve's")
	}
}

func TestMoveKey(t *testing.T) {
	a, b := linked(t)
	_, err := a.Call(Request{Do: "me.create", Name: "Anna"})
	ok(t, err)
	until(t, "both confirmed", func() bool { return b.state().Me.Confirmed && b.state().Me.Name == "Anna" })
	_, err = a.Call(Request{Do: "me.key", ID: b.id(), Yes: true})
	ok(t, err)
	until(t, "has it", func() bool {
		m := a.state().Me
		return b.state().Me.HasKey && len(m.Devices) == 2 && m.Devices[0].HasKey && m.Devices[1].HasKey
	})
	_, err = a.Call(Request{Do: "me.key", ID: b.id()})
	ok(t, err)
	if b.state().Me.HasKey {
		t.Error("still has it")
	}
	if _, err := a.Call(Request{Do: "me.key", ID: a.id()}); err == nil {
		t.Error("nobody has the key")
	}

	// Also if the file says that the other one still has it.
	_, err = b.group.Files.Write(people.Path(a.me(), "keys/"+strings.TrimSuffix(b.id(), ".onion")), []byte("has the key\n"), nil)
	ok(t, err)
	until(t, "said", func() bool { return len(a.group.Holders()) == 2 })
	if _, err := a.Call(Request{Do: "me.key", ID: a.id()}); err == nil || !a.group.HasKey() {
		t.Error("the last one is gone")
	}

	// Each on its own device, at the same time.
	for range 10 {
		_, err = a.Call(Request{Do: "me.key", ID: b.id(), Yes: true})
		ok(t, err)
		until(t, "both", func() bool { return len(a.group.Holders()) == 2 && len(b.group.Holders()) == 2 && b.group.HasKey() })
		var w sync.WaitGroup
		for _, d := range []*dev{a, b} {
			w.Go(func() { d.Call(Request{Do: "me.key", ID: d.id()}) })
		}
		w.Wait()
		if !a.group.HasKey() && !b.group.HasKey() {
			t.Fatal("both are gone")
		}
		if !a.group.HasKey() {
			a, b = b, a
		}
	}
}

// Two people with two devices each. The program finds a device that is there,
// and has one link to a person, not more.
func TestTwoDevicesEach(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	phone, server := newDev(t, "anna-phone"), newDev(t, "ben-server")
	pair(anna, phone)
	pair(ben, server)
	until(t, "all know all", func() bool {
		for _, d := range []*dev{anna, phone, ben, server} {
			if s := d.state(); !s.Me.Confirmed || len(s.Me.Devices) != 2 || len(s.People) != 1 || len(s.People[0].Devices) != 2 {
				return false
			}
		}
		return true
	})
	for _, d := range []*dev{anna, phone} {
		for _, l := range d.node.Friends() {
			l.Close()
		}
	}
	until(t, "apart", func() bool { return len(phone.node.Friends())+len(anna.node.Friends()) == 0 })

	_, err := phone.Call(Request{Do: "person.order", ID: ben.me().String(), List: []string{ben.id(), server.id()}})
	ok(t, err)
	p, _ := phone.trustedPerson(ben.me())
	if o := phone.friendOrder(p); len(o) != 2 || o[0] != ben.Profile.ID {
		t.Error("the user's order does not count", o)
	}
	tr := &tcp.Transport{} // the laptop, which is to be tried first, is not there
	tr.SetAddr(server.Profile.ID, server.listening.String())
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { phone.keepFriends(ctx, tr); close(done) }()
	defer func() { stop(); <-done }()
	until(t, "reached the other device", func() bool {
		l := phone.node.Friends()
		return len(l) == 1 && l[0].Peer == server.Profile.ID
	})

	// Ben changes his mind on the laptop. His server hears of it.
	_, err = ben.Call(Request{Do: "person.trust", ID: anna.me().String()})
	ok(t, err)
	until(t, "unlinked", func() bool { return len(phone.node.Friends())+len(server.node.Friends()) == 0 })
	if dialTo(phone, server) == nil {
		t.Error("the server still lets her in")
	}
}

func TestCardFetchesNothing(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	m, err := anna.myCard(true)
	ok(t, err)
	for _, c := range []struct {
		photo string
		kept  bool
	}{{"https://example.org/x.png", false}, {"data:image/png;base64,AAAA", true}} {
		id, err := ben.addCard(strings.Replace(m.Card, "END:VCARD", "PHOTO:"+c.photo+"\r\nEND:VCARD", 1))
		ok(t, err)
		who, err := person.Parse(id)
		ok(t, err)
		b, _, err := ben.files.Read(ben.contacts()[who].path)
		ok(t, err)
		if strings.Contains(string(b), "PHOTO") != c.kept {
			t.Error(c.photo, string(b))
		}
	}
	if ben.friend(t, "Anna").Trusted {
		t.Error("a card alone is no trust")
	}
}
