package app

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"personalsync/link"
	"personalsync/news"
	"personalsync/post"
)

func (d *dev) call(r Request) any {
	d.t.Helper()
	x, err := d.Call(r)
	ok(d.t, err)
	return x
}

func (d *dev) create(r Request) string {
	d.t.Helper()
	r.Do = "group.create"
	return d.call(r).(map[string]string)["id"]
}

func (d *dev) post(group, text, answers string) string {
	d.t.Helper()
	return d.call(Request{Do: "group.post", ID: group, Text: text, Key: answers}).(map[string]string)["id"]
}

// reads is the feed as text, with answers and unread ones.
func (d *dev) reads() string {
	var out []string
	for _, x := range d.feed() {
		s := x.AuthorName + ": " + x.Text
		if l, err := d.thread(x.Group, x.Key); err == nil {
			for _, p := range l[1:] {
				s += "/" + strings.Repeat(">", p.Depth) + p.AuthorName + ": " + p.Text
			}
		}
		out = append(out, s)
	}
	return strings.Join(out, "|")
}

func (d *dev) sees(title string) (GroupInfo, bool) {
	l := d.browse()
	i := slices.IndexFunc(l, func(g GroupInfo) bool { return g.Title == title })
	if i < 0 {
		return GroupInfo{}, false
	}
	return l[i], true
}

func (d *dev) groupInfoOf(id string) GroupInfo {
	d.t.Helper()
	for _, g := range d.groupList() {
		if g.ID == id {
			return g
		}
	}
	d.t.Fatal(d.Profile.Name(), "has no such group")
	return GroupInfo{}
}

// Subscribing by name works without having looked around first.
func TestSubscribeUnseen(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	g := anna.create(Request{Name: "Lakes", Kind: "public"})
	anna.post(g, "Hello", "")
	ben.call(Request{Do: "group.subscribe", ID: g, Yes: true})
	until(t, "Ben reads it", func() bool { return ben.reads() == "Anna: Hello" })
}

// Anna - Ben - Carl: a public group reaches the friend of a friend, who can answer.
func TestGroups(t *testing.T) {
	anna, ben, carl := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Carl")
	befriended(t, anna, ben)
	befriended(t, ben, carl)
	g := anna.create(Request{Name: "Sum\u00f6 & Holidays 2027", Kind: "public", Text: "Where to go"})
	if !strings.HasSuffix(g, ".sumo-holidays-2027") {
		t.Error(g)
	}
	secret := anna.create(Request{Name: "Secret", Kind: "private", List: []string{ben.me().String()}})
	first := anna.post(g, "To the sea?", "")
	x, found := ben.sees("Sum\u00f6 & Holidays 2027")
	if !found || x.OwnerName != "Anna" || !slices.Equal(x.At, []string{"Anna"}) || x.Here || x.Subscribed {
		t.Fatalf("%+v", x)
	}
	// Looking without subscribing.
	if l := ben.call(Request{Do: "group.posts", ID: g}).([]Thread); len(l) != 1 || l[0].Text != "To the sea?" {
		t.Errorf("%+v", l)
	}
	if ben.reads() != "" {
		t.Error("in the feed without having subscribed")
	}
	if _, found := carl.sees(x.Title); found {
		t.Error("Carl sees it before Ben has it")
	}
	ben.call(Request{Do: "group.subscribe", ID: g, Yes: true})
	until(t, "Ben reads it", func() bool { return ben.reads() == "Anna: To the sea?" })
	if _, found := carl.sees(x.Title); !found {
		t.Fatal("Carl cannot find it")
	}
	if _, found := carl.sees("Secret"); found {
		t.Error("Carl hears of a private group")
	}
	carl.call(Request{Do: "group.subscribe", ID: g, Yes: true})
	until(t, "Carl reads it", func() bool { return strings.HasSuffix(carl.reads(), "To the sea?") })
	if p := carl.feed()[0]; p.Known || p.Read || p.MayDelete || len(p.Way) != 2 || p.Way[0] != "Ben" {
		t.Errorf("%+v", p)
	}
	for len(anna.notes) > 0 {
		<-anna.notes
	}
	answer := carl.post(g, "To the hills!", first)
	anna.hears("answer", "Carl in Sum\u00f6 & Holidays 2027", "To the hills!")
	want := "Anna: To the sea?/>Carl: To the hills!"
	until(t, "all have the answer", func() bool { return anna.reads() == want && ben.reads() == want })

	// Read, ignore, delete.
	if n := ben.groupInfoOf(g).Unread; n != 2 {
		t.Error("unread", n)
	}
	ben.call(Request{Do: "group.read", ID: g, List: []string{first}})
	if n := ben.groupInfoOf(g).Unread; n != 1 {
		t.Error("unread", n)
	}
	ben.call(Request{Do: "group.read", ID: g})
	if n := ben.groupInfoOf(g).Unread; n != 0 {
		t.Error("unread", n)
	}
	ben.call(Request{Do: "person.ignore", ID: carl.me().String(), Yes: true})
	if s := ben.reads(); s != "Anna: To the sea?" {
		t.Error("not ignored:", s)
	}
	if _, err := ben.Call(Request{Do: "group.delete", ID: g, Key: answer}); err == nil {
		t.Error("Ben deleted a post by Carl in a group by Anna")
	}
	anna.call(Request{Do: "group.delete", ID: g, Key: answer}) // her group
	until(t, "deleted", func() bool { return strings.HasSuffix(carl.reads(), "To the sea?") })

	// The private one.
	if _, found := ben.sees("Secret"); !found {
		t.Fatal("Ben is not told")
	}
	ben.call(Request{Do: "group.subscribe", ID: secret, Yes: true})
	ben.post(secret, "hush", "")
	until(t, "private", func() bool { return strings.Contains(anna.reads(), "Ben: hush") })
	if anna.groupInfoOf(secret).Alone || !anna.groupInfoOf(secret).Mine {
		t.Error("Anna's own group with a friend")
	}
	time.Sleep(200 * time.Millisecond)
	for _, x := range carl.news.Groups() {
		if x.Name == secret {
			t.Error("Carl has it")
		}
	}
	// Ending it.
	if _, err := ben.Call(Request{Do: "group.remove", ID: secret}); err == nil {
		t.Error("removed the group of somebody else")
	}
	anna.call(Request{Do: "group.remove", ID: secret})
	until(t, "gone", func() bool { return ben.groupInfoOf(secret).Removed && !strings.Contains(ben.reads(), "hush") })
	if n := anna.create(Request{Name: "Secret", Kind: "private"}); n == secret {
		t.Error("a name was used again")
	}
}

// Each own device has the groups that the user picks for it.
func TestGroupsOnOwnDevices(t *testing.T) {
	anna := somebody(t, "Anna")
	server := newDev(t, "server")
	pair(anna, server)
	until(t, "confirmed", func() bool { return server.state().Me.Confirmed })
	g := anna.create(Request{Name: "Diary", Kind: "private"})
	anna.post(g, "day one", "")
	until(t, "known, but not there", func() bool {
		l := server.groupList()
		return len(l) == 1 && l[0].Subscribed && !l[0].Here && len(l[0].Devices) == 2
	})
	anna.call(Request{Do: "group.carry", ID: g, Key: server.id(), Yes: true, Days: -1}) // chosen from afar
	until(t, "there", func() bool { return server.reads() == "Anna: day one" })
	if !server.groupInfoOf(g).MayPost {
		t.Error("the owner may not post")
	}
	server.post(g, "day two", "")
	until(t, "back", func() bool { return strings.Contains(anna.reads(), "day two") })
	server.call(Request{Do: "group.read", ID: g})
	until(t, "read on both", func() bool { return anna.groupInfoOf(g).Unread == 0 })
	anna.call(Request{Do: "group.carry", ID: g, Key: server.id()})
	until(t, "no longer there", func() bool { return len(server.news.Groups()) == 0 && server.news.Size() == 0 })
	if len(anna.feed()) != 2 {
		t.Error("lost on the other device")
	}
	// After a restart all is as before.
	p := anna.Profile
	ok(t, anna.Stop())
	anna.start(p)
	if len(anna.feed()) != 2 {
		t.Error("lost after a restart")
	}
}

// The settings are signed again when the device that signed them is lost.
func TestSettingsOfLostDevice(t *testing.T) {
	anna := somebody(t, "Anna")
	phone := newDev(t, "phone")
	pair(anna, phone)
	until(t, "confirmed", func() bool { return phone.state().Me.Confirmed })
	g := phone.create(Request{Name: "Trip", Kind: "public"})
	anna.call(Request{Do: "group.carry", ID: g, Yes: true})
	until(t, "there", func() bool { x, _ := anna.news.Group(g); return x.Known })
	anna.call(Request{Do: "device.remove", ID: phone.id()})
	until(t, "signed again", func() bool {
		key, _ := anna.news.Control(g)
		e, ok := anna.news.Get(key)
		return ok && e.Device == anna.Profile.ID
	})
}

func TestShortName(t *testing.T) {
	for s, want := range map[string]string{"Holidays": "holidays", "\u00c9t\u00e9 -- 27!": "ete-27", "\u65e5\u672c": "group", strings.Repeat("ab ", 40): "ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-a"} {
		if got := shortName(s); got != want {
			t.Errorf("%q: %q", s, got)
		}
	}
}

// What was read on a device that keeps more posts stays read.
func TestReadElsewhere(t *testing.T) {
	anna := somebody(t, "Anna")
	g := anna.create(Request{Name: "Lakes", Kind: "public"})
	key := anna.post(g, "Hello", "")
	ok(t, anna.changeMine(g, func(m *mine) { m.Read = []string{"elsewhere"} }))
	anna.call(Request{Do: "group.read", ID: g, List: []string{key}})
	if l := anna.mineOf(g).Read; !slices.Equal(l, []string{"elsewhere", key}) {
		t.Error(l)
	}
	// The list stays short all the same.
	ok(t, anna.changeMine(g, func(m *mine) {
		for i := range 2 * mostReadKeys {
			m.Read = append(m.Read, fmt.Sprint(i))
		}
	}))
	anna.call(Request{Do: "group.read", ID: g, List: []string{key}})
	if l := anna.mineOf(g).Read; len(l) != mostReadKeys || l[len(l)-1] != key {
		t.Error(len(l))
	}
}

// Whoever only looks into a group sees the posts before a large file too.
func TestLookPastLargeFile(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	g := anna.create(Request{Name: "Lakes", Kind: "public", Larger: 20000})
	anna.post(g, "Hello", "")
	time.Sleep(1100 * time.Millisecond) // dates have no fractions
	b := make([]byte, 600_000)
	rand.NewChaCha8([32]byte{}).Read(b)
	_, err := anna.App.write(g, "", "a film", "", []post.File{{Name: "film.bin", Kind: "application/octet-stream", Data: b}})
	ok(t, err)
	if _, found := ben.sees("Lakes"); !found {
		t.Fatal("not found")
	}
	if l := ben.call(Request{Do: "group.posts", ID: g}).([]Thread); len(l) != 2 {
		t.Errorf("%d posts: %+v", len(l), l)
	}
}

// A friend cannot show posts of strangers in a group where they may not write.
func TestLookWithStrangers(t *testing.T) {
	anna, ben, eve := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Eve")
	var g string
	serve := func(_ *link.Link, ch link.Channel, _ []byte) {
		defer ch.Close()
		for _, d := range []*dev{anna, eve} {
			me, _ := d.group.Me()
			p, err := post.New(post.Post{Group: g, Text: "by " + d.Profile.Name()}, d.Profile.Key, me.Statements[d.Profile.ID])
			if err != nil {
				t.Error(err)
			}
			json.NewEncoder(ch).Encode(p.Raw)
		}
	}
	anna.node.FriendServices[newestService] = serve
	befriended(t, anna, ben)
	g = anna.create(Request{Name: "Lakes", Kind: "public", Posting: news.Named})
	if _, found := ben.sees("Lakes"); !found {
		t.Fatal("not found")
	}
	if l := ben.call(Request{Do: "group.posts", ID: g}).([]Thread); len(l) != 1 || l[0].Text != "by anna-laptop" {
		t.Errorf("%+v", l)
	}
}
