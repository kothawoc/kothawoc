package app

import (
	"errors"
	"strings"
	"testing"
)

func TestCall(t *testing.T) {
	a, b := linked(t) // a is a computer, b a phone
	done := make(chan string, 9)
	p := b.Profile
	ok(t, b.Stop())
	b.calls = func(action, number string) error {
		done <- action + number
		if action == "mute" {
			return errors.New("Android refused")
		}
		return nil
	}
	b.start(p)
	until(t, "gone", func() bool { return len(a.node.Links()) == 0 })
	relink(a, b)
	phone := func() *Call { return a.state().Devices[0].Phone }

	// Nothing is told or done before it is allowed.
	ok(t, b.callNow("ringing", "+44 20 7946 0000", "Mum"))
	if err := a.callDo(b.id(), "answer", ""); err == nil || !strings.Contains(err.Error(), "allowed on the phone") {
		t.Error(err)
	}
	if phone() != nil || len(a.notes) > 0 || len(done) > 0 {
		t.Error("told without leave")
	}
	if a.allowCalls(b.id(), true) == nil {
		t.Error("a computer is not a phone")
	}
	ok(t, b.allowCalls(a.id(), true)) // while it rings
	n := <-a.notes
	if n.Title != "Mum" || n.Text != "Is calling. +44 20 7946 0000" || !n.Urgent || len(n.Buttons) != 3 {
		t.Errorf("%+v", n)
	}
	if c := phone(); c == nil || c.Phase != "ringing" || !b.state().Devices[0].MayCall {
		t.Error(c)
	}
	n.Act("answer")
	if s := <-done; s != "answer" {
		t.Error(s)
	}
	n.Act("dial") // is no button
	n.Act("mute")
	if n := <-a.notes; n.Text != "Android refused" {
		t.Error(n)
	}
	if s := <-done; s != "mute" || len(done) > 0 {
		t.Error(s)
	}
	ok(t, b.callNow("active", "", ""))
	if n := <-a.notes; n.Title != "Mum" || len(n.Buttons) != 1 || n.Buttons[0].Key != "end" {
		t.Errorf("%+v", n)
	}
	ok(t, b.callNow("", "", ""))
	if n := <-a.notes; !n.Gone {
		t.Errorf("%+v", n)
	}
	// Android tells twice, and first without the number.
	ok(t, b.callNow("ringing", "", ""))
	if n := <-a.notes; n.Title != "Unknown number" {
		t.Errorf("%+v", n)
	}
	ok(t, b.callNow("ringing", "123456", ""))
	if n := <-a.notes; n.Title != "123456" || n.Text != "Is calling." {
		t.Errorf("%+v", n)
	}
	ok(t, b.callNow("", "", ""))
	if n := <-a.notes; n.Gone || !strings.Contains(n.Text, "not answered") {
		t.Errorf("%+v", n)
	}
	ok(t, b.callNow("", "", "")) // again
	ok(t, a.callDo(b.id(), "dial", "(020) 7946-0000"))
	if s := <-done; s != "dial02079460000" {
		t.Error(s)
	}
	for _, s := range []string{"*21*123#", "", "abc", "1", "+", "1+2", strings.Repeat("1", 21)} {
		if a.callDo(b.id(), "dial", s) == nil {
			t.Error("dials", s)
		}
	}
	d := a.Profile.ID
	if err := a.sendCall(b.Profile.ID, callMessage{Do: "dial", Number: "*21*123#"}); err == nil || len(done) > 0 {
		t.Error("the phone does not check", d.Fingerprint())
	}

	ok(t, b.callNow("ringing", "123456", ""))
	(<-a.notes).Act("reject")
	<-done
	ok(t, b.callNow("", "", ""))
	if n := <-a.notes; !n.Gone {
		t.Errorf("rejected, but %+v", n)
	}

	// A lost connection takes the note away.
	ok(t, b.callNow("ringing", "123456", ""))
	<-a.notes
	for _, l := range a.node.Links() {
		l.Close()
	}
	if n := <-a.notes; !n.Gone {
		t.Errorf("%+v", n)
	}
	relink(a, b)
	if n := <-a.notes; n.Title != "123456" {
		t.Errorf("%+v", n)
	}
	ok(t, b.allowCalls(a.id(), false))
	if n := <-a.notes; !n.Gone || phone() != nil {
		t.Errorf("%+v", n)
	}
}
