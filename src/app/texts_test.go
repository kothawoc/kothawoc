package app

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"slices"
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
		l := []PhoneText{{ID: "2", Thread: "7", Number: "123", Name: "Mum\u202e", Time: 5, Text: "Hello\nyou", Group: "Mum, Dad\n", Pictures: []string{"45", "../4"}, Files: []string{"a\nb.mp4"}}}
		for range most + 20 {
			l = append(l, PhoneText{Text: "x"})
		}
		return l, fail
	}
	var art bytes.Buffer
	ok(t, png.Encode(&art, image.NewRGBA(image.Rect(0, 0, 1500, 300))))
	b.textArt = func(id string) ([]byte, error) {
		if id != "45" {
			return nil, errors.New("secret details")
		}
		return art.Bytes(), nil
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
	if _, err := a.textPicture(b.id(), "45"); err == nil || !strings.Contains(err.Error(), "allowed on the phone") {
		t.Error(err)
	}
	ok(t, b.allowTexts(a.id(), true))
	until(t, "told", func() bool { return a.state().Devices[0].Texts })
	if !b.state().Devices[0].MayTexts || b.state().Devices[0].MayCall || !b.state().HasTexts || a.state().HasTexts {
		t.Error("state")
	}
	l, err := read()
	if err != nil || len(l) != mostTexts || l[0].Name != "Mum" || l[0].Text != "Hello\nyou" || <-asked != "7" {
		t.Errorf("%v %+v", err, l)
	}
	if m := l[0]; m.Group != "Mum, Dad" || !slices.Equal(m.Pictures, []string{"45"}) || strings.Contains(m.Files[0], "\n") {
		t.Errorf("%+v", m)
	}
	if r, err := a.Call(Request{Do: "texts.picture", ID: b.id(), Key: "45"}); err != nil || !strings.HasPrefix(r.(map[string]string)["picture"], "data:image/jpeg;base64,") {
		t.Error(err)
	}
	pic, err := a.textPicture(b.id(), "45")
	ok(t, err)
	if c, _, err := image.DecodeConfig(bytes.NewReader(pic)); err != nil || c.Width != 1000 || c.Height != 200 {
		t.Error(err, c.Width, c.Height)
	}
	for _, id := range []string{"46", "", "4/../5"} {
		if _, err := a.textPicture(b.id(), id); err == nil || strings.Contains(err.Error(), "secret") {
			t.Error(id, err)
		}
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
