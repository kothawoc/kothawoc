package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"personalsync/mail"
	"personalsync/mail/send"
	"personalsync/mail/sign"
	"personalsync/person"
)

func letter(from, to, subject string) string {
	return "From: " + from + "\r\nTo: " + to + "\r\nSubject: " + subject + "\r\nDate: Thu, 31 Dec 2026 10:00:00 +0000\r\nMessage-ID: <" + subject + "@x>\r\n\r\nHello\r\n"
}

func (d *dev) addMail(name, address string) {
	d.t.Helper()
	c := d.contacts()[mustPerson(d.t, d.friend(d.t, name).ID)]
	d.put(c.path, strings.Replace(d.content(c.path), "END:VCARD", "EMAIL:"+address+"\r\nEND:VCARD", 1))
	until(d.t, "address", func() bool { return len(d.friend(d.t, name).Emails) > 0 })
}

func mustPerson(t *testing.T, s string) person.ID {
	t.Helper()
	id, err := person.Parse(s)
	ok(t, err)
	return id
}

func (d *dev) mails() (out []string) {
	for _, m := range d.App.mail("Inbox", 100) {
		out = append(out, m.Subject+" "+m.Signature)
	}
	slices.Sort(out)
	return out
}

func (d *dev) signed(text string) []byte {
	d.t.Helper()
	b, err := d.signMail([]byte(text))
	ok(d.t, err)
	return b
}

func TestDirectMail(t *testing.T) {
	t.Parallel()
	anna, ben, carl := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Carl")
	befriended(t, anna, ben)
	befriended(t, ben, carl)
	phone := newDev(t, "ben-phone")
	pair(ben, phone)
	until(t, "known", func() bool { return len(phone.state().People) == 2 && phone.state().Me.Confirmed })
	ben.addMail("Anna", "Anna@home.example")
	ben.addMail("Carl", "carl@home.example")
	who := ben.me()

	mailTo := func(d *dev, from, to, subject string) {
		t.Helper()
		_, err := d.sender.Add(from, []string{to}, []byte(letter(from, to, subject)))
		ok(t, err)
	}
	// Ben's address came with a card, not from Anna. So it does not count.
	ok(t, anna.claimMail(who, []string{"ben@home.example"}, nil))
	anna.addMail("Ben", "ben@home.example")
	if f := anna.friend(t, "Ben"); f.Mail != send.Direct || f.Emails[0].Confirmed || !f.Emails[0].Claimed {
		t.Errorf("%+v", f)
	}
	if _, yes := anna.mailFriend("ben@home.example"); yes {
		t.Error("goes to whoever claims the address")
	}
	anna.call(Request{Do: "person.email", ID: who.String(), Key: "ben@home.example", Yes: true})
	if _, yes := anna.mailFriend("Ben@Home.example"); !yes {
		t.Error("does not go to Ben")
	}

	// There is no account at all, and it still arrives, on both devices.
	mailTo(anna, "anna@home.example", "ben@home.example", "one")
	until(t, "there", func() bool {
		return slices.Equal(ben.mails(), []string{"one known"}) && slices.Equal(phone.mails(), []string{"one known"})
	})
	until(t, "sent", func() bool { return len(send.List(anna.files)) == 0 })
	if s := anna.sentMail(); len(s) != 1 || !s[0].Ways[0].Direct || s[0].Subject != "one" {
		t.Errorf("%+v", s)
	}
	if m := ben.App.mail("Inbox", 5)[0]; m.By != "Anna" || !m.Direct || !m.Unread {
		t.Errorf("%+v", m)
	}

	// The same from a provider is not there twice, whichever comes first.
	raw := anna.signed(letter("anna@home.example", "ben@home.example", "two"))
	ok(t, ben.takeMail(anna.Profile.ID, raw))
	ok(t, ben.takeMail(anna.Profile.ID, raw))
	if twice, _ := ben.lookAtMail(raw, "Inbox"); !twice {
		t.Error("kept twice")
	}
	raw = anna.signed(letter("anna@home.example", "ben@home.example", "three"))
	if twice, _ := ben.lookAtMail(raw, "Inbox"); twice {
		t.Error("it was not there")
	}
	ok(t, ben.takeMail(anna.Profile.ID, raw))
	if l := ben.mails(); !slices.Equal(l, []string{"one known", "two known"}) { // three was only looked at
		t.Error(l)
	}

	// What is not from a friend, or not theirs, is refused.
	bad := map[string][]byte{
		"not signed":           []byte(letter("anna@home.example", "ben@home.example", "bad")),
		"from somebody else":   anna.signed(letter("carl@home.example", "ben@home.example", "bad")),
		"from an unknown":      anna.signed(letter("bank@home.example", "ben@home.example", "bad")),
		"signed by another":    carl.signed(letter("anna@home.example", "ben@home.example", "bad")),
		"changed":              []byte(strings.Replace(string(raw), "Hello", "Hallo", 1)),
		"with somebody's name": anna.signed("Sender: carl@home.example\r\n" + letter("Carl <carl@home.example>, anna@home.example", "ben@home.example", "bad")),
	}
	for name, b := range bad {
		if ben.takeMail(anna.Profile.ID, b) == nil {
			t.Errorf("took mail %s", name)
		}
	}
	if ben.takeMail(phone.Profile.ID, raw) == nil {
		t.Error("took it from who is no friend")
	}
	// The other side does not take it, and it may not go another way: Anna is asked.
	anna.call(Request{Do: "person.mail", ID: who.String(), Kind: send.Only})
	mailTo(anna, "other@home.example", "ben@home.example", "four")
	until(t, "asked", func() bool { l := anna.outbox(); return len(l) == 1 && l[0].Ask != "" })
	anna.call(Request{Do: "outbox.drop", ID: anna.outbox()[0].ID})
	until(t, "dropped", func() bool { return len(anna.outbox()) == 0 })
	// Never directly.
	anna.call(Request{Do: "person.mail", ID: who.String(), Kind: send.Never})
	if _, yes := anna.mailFriend("ben@home.example"); yes {
		t.Error("against the rule")
	}
	anna.call(Request{Do: "person.mail", ID: who.String(), Kind: send.Direct})
	// Two contacts with one address: nobody gets it directly.
	anna.put("contacts/personal/x.vcf", "BEGIN:VCARD\r\nVERSION:4.0\r\nFN:X\r\nEMAIL:mailto:BEN@home.example\r\nEND:VCARD\r\n")
	if _, yes := anna.mailFriend("ben@home.example"); yes || !anna.friend(t, "Ben").Emails[0].Shared {
		t.Error("two have the address")
	}
	ok(t, anna.files.Remove("contacts/personal/x.vcf", nil))

	// Ben is away; it comes when the phone, which is on, meets Anna.
	for _, l := range append(anna.node.Friends(), ben.node.Links()...) {
		l.Close()
	}
	until(t, "away", func() bool { return len(anna.node.Friends()) == 0 })
	mailTo(anna, "anna@home.example", "ben@home.example", "five")
	time.Sleep(300 * time.Millisecond)
	if l := anna.outbox(); len(l) != 1 || !strings.Contains(l[0].Text, "directly") {
		t.Errorf("%+v", l)
	}
	ok(t, dialTo(phone, anna))
	until(t, "on the phone", func() bool { return slices.Contains(phone.mails(), "five known") && len(anna.outbox()) == 0 })
}

func TestLearnFromMail(t *testing.T) {
	t.Parallel()
	anna, ben, eve := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Eve")
	from := func(d *dev, address, subject string) []byte {
		return d.signed(letter("Somebody <"+address+">", "anna@home.example", subject))
	}

	b := from(ben, "Ben@home.example", "one")
	by, _, err := sign.Check(b)
	if s, yes := signer(b, by); err != nil || !yes || s.Person != ben.me() {
		t.Fatal("does not say who it is from", err)
	}
	// The statement cannot be exchanged, nor added.
	other := strings.Replace(string(b), sign.Statement(b), sign.Statement(from(eve, "x@x", "x")), 1)
	if _, _, err := sign.Check([]byte(other)); err == nil {
		t.Error("another statement passes")
	}
	plain, err := sign.Sign([]byte(letter("ben@home.example", "a@a", "x")), ben.Profile.Key)
	ok(t, err)
	if _, _, err := sign.Check(append([]byte(sign.StatementField+": x\r\n"), plain...)); err == nil {
		t.Error("an added statement passes")
	}
	l := strings.ToLower(string(sign.StripAll(b)))
	if strings.Contains(l, "personalsync") || strings.Contains(l, "kothawoc") {
		t.Error("something is left", l)
	}

	anna.lookAtMail(b, "Junk")
	if len(anna.writers()) != 0 {
		t.Error("learnt from junk")
	}
	anna.lookAtMail(b, "Inbox")
	anna.lookAtMail(from(ben, "ben@home.example", "two"), "Inbox")
	w := anna.state().Writers
	if len(w) != 1 || w[0].Address != "ben@home.example" || w[0].ID != ben.me().String() || w[0].Wrong || w[0].Several || w[0].Name != "Somebody" {
		t.Fatalf("%+v", w)
	}
	if len(anna.state().People) != 0 {
		t.Error("became a contact without being asked")
	}
	// She has a contact with that address, which becomes Ben's card.
	const card = "contacts/personal/b.vcf"
	anna.put(card, "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:b\r\nFN:Benny\r\nEMAIL;TYPE=home:ben@home.example\r\nNOTE:from school\r\nEND:VCARD\r\n")
	if w := anna.writers(); w[0].Contact != "Benny" || w[0].Wrong {
		t.Errorf("%+v", w)
	}
	anna.call(Request{Do: "person.meet", ID: ben.me().String(), Key: "ben@home.example", Yes: true})
	f := anna.friend(t, "Benny")
	if f.Trusted || f.Linked || f.ID != ben.me().String() || f.Emails[0].Confirmed || len(anna.writers()) != 0 || !strings.Contains(anna.content(card), "NOTE:from school") {
		t.Errorf("%+v", f)
	}
	// Both know each other from mail now, and tick. Then they connect.
	ben.lookAtMail(from(anna, "anna@home.example", "hi"), "Inbox")
	ben.call(Request{Do: "person.meet", ID: anna.me().String(), Key: "anna@home.example", Yes: true})
	ben.call(Request{Do: "person.trust", ID: anna.me().String(), Yes: true})
	if dialTo(ben, anna) == nil {
		t.Error("connected although only one of them wants to")
	}
	anna.call(Request{Do: "person.trust", ID: ben.me().String(), Yes: true})
	ok(t, dialTo(ben, anna))
	until(t, "linked", func() bool { return anna.friend(t, "Benny").Linked && ben.state().People[0].Linked })

	// Eve writes with Ben's address.
	forged := from(eve, "ben@home.example", "forged")
	anna.lookAtMail(forged, "Inbox")
	if w := anna.writers(); len(w) != 1 || !w[0].Wrong || w[0].Contact != "Benny" {
		t.Errorf("%+v", w)
	}
	if _, err := anna.Call(Request{Do: "person.meet", ID: eve.me().String(), Key: "ben@home.example", Yes: true}); err == nil {
		t.Error("took Ben's place")
	}
	tagged := func(raw []byte, want ...string) {
		t.Helper()
		_, tags := anna.lookAtMail(raw, "Inbox")
		key := mail.Incoming("x", raw)
		_, err := mail.Deliver(anna.files, key, raw, mail.State{Folder: "Inbox", Flags: []string{"signed", "suspicious", `\Seen`}, Tags: tags, Received: time.Now()})
		ok(t, err)
		if s, _, _ := mail.StateOf(anna.files, key); !slices.Equal(s.Flags, append([]string{`\seen`}, want...)) {
			t.Errorf("%q, not %q", s.Flags, want)
		}
	}
	tagged(from(ben, "ben@home.example", "real"), mail.TagSigned)
	tagged(from(anna, "anna@home.example", "own"), mail.TagSigned)
	tagged(from(eve, "nobody@home.example", "whoever that is"))
	anna.call(Request{Do: "person.meet", ID: eve.me().String(), Key: "nobody@home.example"})
	tagged([]byte(strings.Replace(string(from(ben, "ben@home.example", "changed")), "changed", "altered", 1)))
	tagged([]byte(letter("ben@home.example", "anna@home.example", "not signed")))
	tagged(forged, mail.TagSuspicious)
	if l := anna.App.mail("Inbox", 1); l[0].Signature != "other" || l[0].By != "Benny" {
		t.Errorf("%+v", l)
	}
	anna.call(Request{Do: "person.meet", ID: eve.me().String(), Key: "ben@home.example"})
	anna.lookAtMail(forged, "Inbox")
	if w := anna.writers(); len(w) != 0 {
		t.Errorf("it comes back %+v", w)
	}
	// Two claim an address of nobody she knows.
	anna.lookAtMail(from(eve, "new@home.example", "a"), "Inbox")
	carl := somebody(t, "Carl")
	anna.lookAtMail(from(carl, "new@home.example", "a"), "Inbox")
	if w := anna.writers(); len(w) != 2 || !w[0].Several || !w[1].Several {
		t.Errorf("%+v", w)
	}
	anna.call(Request{Do: "me.mail", Kind: "learn"})
	anna.call(Request{Do: "me.mail", Kind: "tell"})
	if m := anna.state().Me; m.Learns || m.Tells {
		t.Errorf("%+v", m)
	}
	n := len(anna.writers())
	anna.lookAtMail(from(eve, "newer@home.example", "a"), "Inbox")
	if len(anna.writers()) != n || sign.Statement(from(anna, "a@a", "x")) != "" {
		t.Error("the choices do not count")
	}
}
