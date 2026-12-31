package app

import (
	"testing"
	"time"
)

func TestPeople(t *testing.T) {
	a := newDev(t, "a")
	put := func(name, text string) {
		_, err := a.files.Write("contacts/personal/"+name+".vcf", []byte("BEGIN:VCARD\r\nVERSION:3.0\r\nUID:"+name+"\r\n"+text+"END:VCARD\r\n"), nil)
		ok(t, err)
	}
	put("1", "FN:Ada Lovelace\r\nTEL;TYPE=CELL:+44 7700 900-123\r\nTEL;TYPE=work,voice:020 7946 0000\r\nTEL:*21*5#\r\n")
	put("2", "FN:Bob\r\nTEL:tel:+1-202-555-0123;ext=5\r\n")
	put("3", "FN:Nobody\r\n")
	if l := a.findPeople("love ad"); len(l) != 2 || l[0] != (Person{"Ada Lovelace", "+447700900123", "cell"}) || l[1].Kind != "work" {
		t.Error(l)
	}
	if l := a.findPeople("202 555"); len(l) != 1 || l[0] != (Person{"Bob", "+12025550123", ""}) {
		t.Error(l)
	}
	if l := a.findPeople(" "); len(l) != 0 {
		t.Error(l)
	}
	put("2", "FN:Robert\r\nTEL:12345\r\n")
	if len(a.findPeople("bob")) != 0 || len(a.findPeople("rob")) != 1 {
		t.Error("not read again")
	}
}

func TestTexts(t *testing.T) {
	a, b := linked(t) // b is a phone
	done := make(chan string, 9)
	p, q := b.Profile, a.Profile
	ok(t, b.Stop())
	ok(t, a.Stop())
	b.calls = func(action, number string) error { done <- action + " " + number; return nil }
	b.text = func(number, text string) error { done <- number + " " + text; return nil }
	a.media = func(player, action string, _ int) error { done <- player + " " + action; return nil }
	b.start(p)
	a.start(q)
	relink(a, b)
	if a.sendText(b.id(), "12345", "hi") == nil {
		t.Error("without leave")
	}
	ok(t, b.allowCalls(a.id(), true))
	ok(t, a.sendText(b.id(), "+44 12345", "Hi\nthere"))
	if s := <-done; s != "+4412345 Hi\nthere" {
		t.Error(s)
	}
	for _, err := range []error{a.sendText(b.id(), "*21#", "x"), a.sendText(b.id(), "12345", " "), b.sendText(a.id(), "12345", "x")} {
		if err == nil {
			t.Error("accepted")
		}
	}

	// What plays pauses during a call, and only that goes on afterwards.
	a.mediaNow([]Player{{ID: "vlc", Playing: true}, {ID: "mpv"}})
	ok(t, b.callNow("ringing", "12345", ""))
	if s := <-done; s != "vlc pause" {
		t.Error(s)
	}
	ok(t, b.callNow("active", "12345", ""))
	time.Sleep(50 * time.Millisecond)
	ok(t, b.callNow("", "", ""))
	if s := <-done; s != "vlc resume" {
		t.Error(s)
	}
	ok(t, a.keepPlaying(true))
	ok(t, b.callNow("ringing", "12345", ""))
	time.Sleep(100 * time.Millisecond)
	if len(done) > 0 {
		t.Error(<-done)
	}
}
