package app

import (
	"strings"
	"testing"
	"time"

	"personalsync/person"
	"personalsync/post"
)

func (d *dev) say(to person.ID, text string) {
	d.t.Helper()
	_, err := d.Call(Request{Do: "talk.say", ID: to.String(), Text: text})
	ok(d.t, err)
}

// talkOf is a conversation as text: "> " is before what the user wrote, and "?" after
// what has not arrived.
func (d *dev) talkOf(with person.ID) string {
	var out []string
	for _, m := range d.messages(with) {
		s := m.Text
		if m.Mine {
			s = "> " + s
			if !m.Arrived {
				s += "?"
			}
		}
		out = append(out, s)
	}
	return strings.Join(out, "|")
}

func (d *dev) hears(what, title, text string) Note {
	d.t.Helper()
	select {
	case n := <-d.notes:
		if n.Title != title || n.Text != text {
			d.t.Errorf("%s: %+v", what, n)
		}
		return n
	case <-time.After(15 * time.Second):
		d.t.Fatal("no notification: ", what)
	}
	return Note{}
}

func TestTalk(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	for _, s := range []string{"one", "two", "three\nlines", "four"} {
		anna.say(ben.me(), s)
	}
	until(t, "arrived in order", func() bool {
		return ben.talkOf(anna.me()) == "one|two|three\nlines|four" && anna.talkOf(ben.me()) == "> one|> two|> three\nlines|> four"
	})
	if f := ben.friend(t, "Anna"); f.Unread != 4 || f.Last == nil || f.Last.Text != "four" {
		t.Errorf("%+v", f)
	}
	for len(ben.notes) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(600 * time.Millisecond)
	for len(ben.notes) > 0 {
		<-ben.notes
	}
	_, err := ben.Call(Request{Do: "talk.read", ID: anna.me().String()})
	ok(t, err)
	if n := <-ben.notes; !n.Gone {
		t.Errorf("%+v", n)
	}
	if ben.friend(t, "Anna").Unread != 0 {
		t.Error("still unread")
	}
	// An answer.
	l := ben.messages(anna.me())
	_, err = ben.Call(Request{Do: "talk.say", ID: anna.me().String(), Text: "yes", Key: l[1].Key})
	ok(t, err)
	anna.hears("answer", "Ben", "yes")
	a := anna.messages(ben.me())
	if a[4].Answers != a[1].Key || a[4].Mine {
		t.Errorf("%+v", a[4])
	}
	// Deleting: only one's own, on both sides.
	if _, err := ben.Call(Request{Do: "talk.delete", ID: anna.me().String(), Key: l[0].Key}); err == nil {
		t.Error("deleted what somebody else wrote")
	}
	_, err = anna.Call(Request{Do: "talk.delete", ID: ben.me().String(), Key: a[2].Key})
	ok(t, err)
	until(t, "deleted on both", func() bool {
		return ben.talkOf(anna.me()) == "one|two|four|> yes" && anna.talkOf(ben.me()) == "> one|> two|> four|yes"
	})
	until(t, "the file is gone", func() bool {
		for _, r := range ben.files.List(talkDir) {
			if b, _, err := ben.files.Read(r.Path); err == nil && strings.Contains(string(b), "three") {
				return false
			}
		}
		return true
	})
}

// A message is written while nobody is there. Any device of the one brings it to any
// device of the other, and all then have it.
func TestTalkAway(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	phone := newDev(t, "anna-phone")
	pair(anna, phone)
	until(t, "confirmed", func() bool { return phone.state().Me.Confirmed && len(phone.state().People) == 1 })
	for _, l := range anna.node.Friends() {
		l.Close()
	}
	until(t, "apart", func() bool { return len(anna.node.Friends())+len(ben.node.Friends()) == 0 })
	anna.say(ben.me(), "later")
	if s := anna.talkOf(ben.me()); s != "> later?" {
		t.Error(s)
	}
	until(t, "on the phone too", func() bool { return phone.talkOf(ben.me()) == "> later?" })
	ok(t, dialTo(phone, ben)) // the laptop, on which it was written, has no link
	until(t, "delivered by the phone, and known everywhere", func() bool {
		return ben.talkOf(anna.me()) == "later" && phone.talkOf(ben.me()) == "> later" && anna.talkOf(ben.me()) == "> later"
	})
	ben.say(anna.me(), "thanks")
	until(t, "answer on both", func() bool {
		return anna.talkOf(ben.me()) == "> later|thanks" && phone.talkOf(ben.me()) == "> later|thanks"
	})
	// What was read on one is read on the other.
	_, err := phone.Call(Request{Do: "talk.read", ID: ben.me().String()})
	ok(t, err)
	until(t, "read", func() bool { return anna.friend(t, "Ben").Unread == 0 })
	// The laptop also delivers it, which changes nothing.
	ok(t, dialTo(anna, ben))
	time.Sleep(500 * time.Millisecond)
	if s := ben.talkOf(anna.me()); s != "later|> thanks" {
		t.Error(s)
	}
}

func TestTalkRefuses(t *testing.T) {
	anna, ben, eve := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Eve")
	befriended(t, anna, ben)
	befriended(t, eve, ben)
	link := eve.node.Friends()[0]
	make := func(by *dev, group string, p post.Post) []byte {
		me, _ := by.group.Me()
		p.Group = group
		if p.Control == "" {
			p.Text = "bad"
		}
		q, err := post.New(p, by.Profile.Key, me.Statements[by.Profile.ID])
		ok(t, err)
		return q.Raw
	}
	eves := post.Conversation(eve.me(), ben.me())
	for name, raw := range map[string][]byte{
		"another author":       make(anna, eves, post.Post{}),
		"another conversation": make(eve, post.Conversation(anna.me(), ben.me()), post.Post{}),
		"the future":           make(eve, eves, post.Post{Date: time.Now().Add(48 * time.Hour)}),
		"nonsense":             []byte("hello"),
		"too large":            []byte(strings.Repeat("x", post.Most+1)),
	} {
		if err := eve.handOver(link, raw); err == nil || err == errAway {
			t.Error("took", name, err)
		}
	}
	anna.say(ben.me(), "hello")
	until(t, "arrived", func() bool { return ben.talkOf(anna.me()) == "hello" })
	id := ben.conversation(anna.me()).list[0].ID
	ok(t, eve.handOver(link, make(eve, eves, post.Post{Control: "cancel <" + id + ">"}))) // allowed, but it does nothing
	time.Sleep(500 * time.Millisecond)
	if ben.talkOf(anna.me()) != "hello" || ben.talkOf(eve.me()) != "" {
		t.Error("Eve deleted it")
	}
	// Deleted before it came.
	p, err := post.Parse(make(eve, eves, post.Post{}))
	ok(t, err)
	ok(t, eve.handOver(link, make(eve, eves, post.Post{Control: "cancel <" + p.ID + ">"})))
	ok(t, eve.handOver(link, p.Raw))
	if s := ben.talkOf(eve.me()); s != "" {
		t.Error(s)
	}
	// Strangers, and those without the tick.
	var from = ben.node.Friends()[0]
	for _, l := range ben.node.Friends() {
		if l.Peer == eve.Profile.ID {
			from = l
		}
	}
	ok(t, ben.takeMessage(from, make(eve, eves, post.Post{})))
	if _, err := ben.Call(Request{Do: "person.trust", ID: eve.me().String()}); err != nil {
		t.Fatal(err)
	}
	if ben.takeMessage(from, make(eve, eves, post.Post{})) == nil {
		t.Error("took it from somebody who is not trusted")
	}
	if _, err := ben.Call(Request{Do: "talk.say", ID: eve.me().String(), Text: "x"}); err == nil {
		t.Error("nobody would get that")
	}
}
