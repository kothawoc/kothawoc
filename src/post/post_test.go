package post

import (
	"bytes"
	"crypto/ed25519"
	"reflect"
	"strings"
	"testing"
	"time"

	"personalsync/identity"
	"personalsync/mail/sign"
	"personalsync/person"
)

type writer struct {
	key ed25519.PrivateKey // of the device
	who ed25519.PrivateKey
	s   person.Statement
}

func newWriter(t *testing.T) writer {
	w := writer{}
	for _, k := range []*ed25519.PrivateKey{&w.key, &w.who} {
		x, err := person.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		*k = x
	}
	w.s = person.Sign(w.who, identity.ID(person.Of(w.key)), false, time.Now())
	return w
}

func (w writer) post(t *testing.T, p Post) Post {
	t.Helper()
	q, err := New(p, w.key, w.s)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestPost(t *testing.T) {
	w := newWriter(t)
	long := strings.Repeat("long line \u00e9 ", 300)
	for _, text := range []string{"Hello", "two\nlines\n\nand = more", ".\n..\nFrom x\n-- \nme", long, "\u65e5\u672c\u8a9e \U0001F600", "a\ttab"} {
		p := w.post(t, Post{Group: "g.x", Subject: strings.Repeat("\u00fcber alles ", 20), Name: "Zo\u00eb \"Z\" <a@b>", Text: text, References: []string{"a@b", "c@d"}})
		if p.Text != strings.ReplaceAll(strings.TrimRight(text, " "), "-- \n", "--\n") {
			t.Errorf("%q became %q", text, p.Text)
		}
		if p.Name != "Zo\u00eb \"Z\" <a@b>" || p.Author != person.Of(w.who) || p.Subject != strings.TrimSpace(strings.Repeat("\u00fcber alles ", 20)) || !reflect.DeepEqual(p.References, []string{"a@b", "c@d"}) {
			t.Errorf("%+v", p)
		}
		for l := range bytes.SplitSeq(p.Raw, []byte("\r\n")) {
			if len(l) > 990 || bytes.ContainsAny(l, "\r\n") {
				t.Errorf("bad line of %d", len(l))
			}
		}
	}
	p := w.post(t, Post{Group: "g", Subject: "a\r\nControl: cancel <x@y>", Name: "x\r\nBcc: y", Text: "\u202ex\x1b[31m\u200d"})
	if p.Control != "" || p.Subject != "a  Control: cancel <x@y>" || p.Text != "x[31m\u200d" {
		t.Errorf("%q %q %q", p.Subject, p.Control, p.Text)
	}
	if _, err := New(Post{Group: "g", Text: " \n"}, w.key, w.s); err == nil {
		t.Error("an empty one")
	}
	if _, err := New(Post{Group: "g", Text: strings.Repeat("x", Most)}, w.key, w.s); err == nil {
		t.Error("too large")
	}
	var many []string
	for range 200 {
		many = append(many, strings.Repeat("a", 60)+"@b")
	}
	many[0] = "first@b"
	if p := w.post(t, Post{Group: "g", Text: "x", References: many}); len(p.References) != mostReferences || p.References[0] != "first@b" {
		t.Error(p.References)
	}
}

func TestForged(t *testing.T) {
	w, x := newWriter(t), newWriter(t)
	raw := string(w.post(t, Post{Group: "g.x", Subject: "s", Text: "hello", Name: "W"}).Raw)
	if _, err := Parse([]byte("Path: a!b!.POSTED\r\nX-Other: 1\r\n" + raw)); err != nil {
		t.Error("fields that are not signed may be added:", err)
	}
	for name, s := range map[string]string{
		"text":            strings.Replace(raw, "hello", "hullo", 1),
		"space":           strings.Replace(raw, "hello", "hello ", 1),
		"group":           strings.Replace(raw, "Newsgroups: g.x", "Newsgroups: g.y", 1),
		"control":         "Control: cancel <a@b>\r\n" + raw,
		"references":      "References: <a@b>\r\n" + raw,
		"second group":    "Newsgroups: g.y\r\n" + raw,
		"second text":     "Subject: other\r\n" + raw,
		"other statement": strings.Replace(raw, w.s.String(), x.s.String(), 1),
		"no signature":    raw[strings.Index(raw, "From:"):],
	} {
		if s == raw {
			t.Fatal(name, "changed nothing")
		}
		if _, err := Parse([]byte(s)); err == nil {
			t.Error("accepted another", name)
		}
	}
	if _, err := New(Post{Group: "g", Text: "x"}, x.key, w.s); err == nil {
		t.Error("a device signed for somebody whose it is not")
	}
	gone := person.Sign(w.who, w.s.Device, true, time.Now())
	if _, err := New(Post{Group: "g", Text: "x"}, w.key, gone); err == nil {
		t.Error("a removed device")
	}
	// From is somebody else, although all is signed.
	b := strings.ReplaceAll(string(sign.Strip([]byte(raw))), person.Of(w.who).String()+"@"+Domain, person.Of(x.who).String()+"@"+Domain)
	s, err := sign.SignPost([]byte(b), w.key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(s); err == nil {
		t.Error("in another's name")
	}
	// Mail is not a post, and a post no mail.
	if s, err = sign.Sign([]byte(raw), w.key); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(s); err == nil {
		t.Error("took a mail for a post")
	}
	if _, _, err := sign.Check([]byte(raw)); err == nil {
		t.Error("took a post for a mail")
	}
}

func TestCancels(t *testing.T) {
	w := newWriter(t)
	p := w.post(t, Post{Group: "g", Control: "cancel <a@b>"})
	if id, ok := p.Cancels(); !ok || id != "a@b" {
		t.Error(id, ok)
	}
	for _, c := range []string{"", "cancel", "cancel a@b", "newgroup x", "cancel <a@b> <c@d>"} {
		if _, ok := (Post{Control: c}).Cancels(); ok {
			t.Error(c)
		}
	}
	a, b := person.Of(w.who), person.Of(w.key)
	if Conversation(a, b) != Conversation(b, a) || Conversation(a, b) == Conversation(a, a) {
		t.Error("names of conversations")
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("From: a@b\r\n\r\nx"))
	f.Fuzz(func(t *testing.T, b []byte) { Parse(b) })
}

func TestPostWithCard(t *testing.T) {
	w := newWriter(t)
	card := "BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Zo\u00eb = \"Z\"\r\nNOTE:" + strings.Repeat("long ", 400) + "\r\nEND:VCARD\r\n"
	p := w.post(t, Post{Group: "g.x", Subject: "s", Text: "Contact: Zo\u00eb\nsecond", Card: card})
	if p.Text != "Contact: Zo\u00eb\nsecond" || strings.TrimSpace(p.Card) != strings.TrimSpace(card) {
		t.Errorf("%q %q", p.Text, p.Card)
	}
	if q, err := Parse(p.Raw); err != nil || q.Card != p.Card {
		t.Error(err)
	}
	if _, err := Parse(bytes.Replace(p.Raw, []byte("BEGIN:VCARD"), []byte("BEGIN:XCARD"), 1)); err == nil {
		t.Error("the card is not signed")
	}
	if p := w.post(t, Post{Group: "g.x", Subject: "s", Text: "no card"}); p.Card != "" {
		t.Error(p.Card)
	}
}
