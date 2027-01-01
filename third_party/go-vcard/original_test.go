package vcard

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// forgetOriginals lets tests compare a decoded card with one made by hand.
func forgetOriginals(c Card) {
	for _, fields := range c {
		for _, f := range fields {
			f.orig = nil
		}
	}
}

func TestUnchangedFieldsKeepTheirText(t *testing.T) {
	const in = "BEGIN:VCARD\r\nVERSION:3.0\r\n" +
		"CATEGORIES:work,friends\\,close\r\n" +
		"N:Smith\\;Jones;Ann;;;\r\n" +
		"TEL;TYPE=\"cell,voice\":1\r\n" +
		"END:VCARD\r\n"
	c, err := NewDecoder(strings.NewReader(in)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	NewEncoder(&b).Encode(c)
	if b.String() != in {
		t.Errorf("got %q", b.String())
	}
	c.Get("TEL").Value = "2"
	c.Get("TEL").Params["TYPE"][0] = "home"
	b.Reset()
	NewEncoder(&b).Encode(c)
	if s := b.String(); !strings.Contains(s, "TYPE=home") || !strings.Contains(s, ":2\r\n") {
		t.Errorf("a change was ignored: %q", s)
	}
}

func TestEscapedSemicolon(t *testing.T) {
	const line = `N:Smith\;Jones\\x\, y;Ann;;;`
	card, err := NewDecoder(strings.NewReader("BEGIN:VCARD\r\nVERSION:3.0\r\n" + line + "\r\nEND:VCARD\r\n")).Decode()
	if err != nil {
		t.Fatal(err)
	}
	if got := formatLine("N", &Field{Value: card.Value("N")}); got != line {
		t.Errorf("got %s, want %s", got, line)
	}
}

func TestList(t *testing.T) {
	want := []string{"work", `a,b`, `c\d`, "x;y"}
	f := NewList("CATEGORIES", want)
	line := formatLine("CATEGORIES", f)
	if line != `CATEGORIES:work,a\,b,c\\d,x\;y` || !slices.Equal(f.List(), want) {
		t.Error(line, f.List())
	}
	if _, f, err := parseLine(line); err != nil || !slices.Equal(f.List(), want) {
		t.Error(f.List(), err)
	}
	if _, f, _ := parseLine(`CATEGORIES: a ,,b\`); len(f.List()) != 2 {
		t.Error(f.List())
	}
	f = &Field{Value: "a,b"}
	if !slices.Equal(f.List(), []string{"a", "b"}) {
		t.Error(f.List())
	}
}

func TestUnusualParams(t *testing.T) {
	for line, want := range map[string]struct {
		value string
		types []string
	}{
		`TEL;TYPE="home","cell":1`:        {"1", []string{"home", "cell"}},
		`TEL;TYPE="home,cell",pref:1`:     {"1", []string{"home", "cell", "pref"}},
		`TEL;X="a\, \"b\" c:\d";TYPE=x:1`: {"1", []string{"x"}},
		`TEL;CELL:1`:                      {"1", nil},
		`TEL;X="no end;TYPE=x:1`:          {"1", []string{"x"}},
		`TEL;TYPE=:1`:                     {"1", []string{""}},
	} {
		c, err := NewDecoder(strings.NewReader("BEGIN:VCARD\r\nVERSION:3.0\r\n" + line + "\r\nEND:VCARD\r\n")).Decode()
		if err != nil {
			t.Fatal(err)
		}
		f := c.Get(FieldTelephone)
		if f == nil {
			t.Errorf("%s was lost", line)
		} else if f.Value != want.value || !slices.Equal(f.Params[ParamType], want.types) {
			t.Errorf("%s: %q %q", line, f.Value, f.Params)
		}
	}
}

// A changed field is written with its parameters so that they can be read again.
func TestParamsOfChangedField(t *testing.T) {
	const in = "BEGIN:VCARD\r\nVERSION:4.0\r\nADR;LABEL=\"1 High St; Town: UK\\nEarth\";TYPE=home:;;1 High St;Town;;;UK\r\nEND:VCARD\r\n"
	c, err := NewDecoder(strings.NewReader(in)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	want := c.Get(FieldAddress)
	want.Value = ";;2 High St;Town;;;UK"
	var b bytes.Buffer
	if err := NewEncoder(&b).Encode(c); err != nil {
		t.Fatal(err)
	}
	if c, err = NewDecoder(&b).Decode(); err != nil {
		t.Fatal(err)
	}
	got := c.Get(FieldAddress)
	if got.Value != want.Value || got.Params.Get("LABEL") != want.Params.Get("LABEL") || got.Params.Get(ParamType) != "home" {
		t.Errorf("got %q %q", got.Value, got.Params)
	}
}
