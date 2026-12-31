package app

import (
	"errors"
	"strings"
	"testing"
)

func TestReadTexts(t *testing.T) {
	a, b := linked(t) // b is a phone
	p := b.Profile
	ok(t, b.Stop())
	var fail error
	asked := make(chan string, 9)
	b.texts = func(thread string, before int64, most int) ([]PhoneText, error) {
		asked <- thread
		l := []PhoneText{{ID: "2", Thread: "7", Number: "123", Name: "Mum\u202e", Time: 5, Text: "Hello\nyou"}}
		for range most + 20 {
			l = append(l, PhoneText{Text: "x"})
		}
		return l, fail
	}
	b.start(p)
	until(t, "gone", func() bool { return len(a.node.Links()) == 0 })
	relink(a, b)
	read := func() ([]PhoneText, error) {
		_, err := a.Call(Request{Do: "texts", ID: b.id(), Key: "7", Before: 9})
		if err != nil {
			return nil, err
		}
		return a.readTexts(b.id(), "7", 9)
	}
	refused := func() {
		t.Helper()
		if _, err := read(); err == nil || !strings.Contains(err.Error(), "allowed on the phone") || len(asked) > 0 {
			t.Error(err)
		}
	}
	refused()
	ok(t, b.allowTexts(a.id(), true))
	until(t, "told", func() bool { return a.state().Devices[0].Texts })
	if !b.state().Devices[0].MayTexts || b.state().Devices[0].MayCall || !b.state().HasTexts || a.state().HasTexts {
		t.Error("state")
	}
	l, err := read()
	if err != nil || len(l) != mostTexts || l[0].Name != "Mum" || l[0].Text != "Hello\nyou" || <-asked != "7" {
		t.Errorf("%v %+v", err, l)
	}
	<-asked
	fail = errors.New("Android refused")
	if _, err := read(); err == nil || err.Error() != "Android refused" {
		t.Error(err)
	}
	<-asked
	ok(t, b.allowTexts(a.id(), false))
	until(t, "told", func() bool { return !a.state().Devices[0].Texts })
	refused()
	ok(t, b.allowCalls(a.id(), false))
	if a.allowTexts(b.id(), true) == nil {
		t.Error("a computer has no texts")
	}
	if _, err := b.readTexts(a.id(), "", 0); err == nil {
		t.Error("read from a computer")
	}
}
