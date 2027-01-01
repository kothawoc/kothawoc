package nntp

import (
	"bufio"
	"bytes"
	"io"
	"net/textproto"
	"strings"
	"testing"
)

func TestUnflow(t *testing.T) {
	for in, want := range map[string]string{
		"One long \nline.\nNext\n":            "One long line.\nNext\n",
		"\nA\n":                               "\nA\n",
		"> quoted \n> on\n>> deeper \nmine\n": "> quoted on\n>> deeper \nmine\n",
		" >not a quote\n":                     ">not a quote\n",
		"Text \n-- \nAnna\n":                  "Text \n-- \nAnna\n",
		"":                                    "\n",
	} {
		if got := unflow(in, false); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := unflow("ab \ncd", true); got != "abcd\n" {
		t.Error(got)
	}
}

func parse(t *testing.T, s string) (Message, error) {
	r := bufio.NewReader(strings.NewReader(strings.ReplaceAll(s, "\n", "\r\n")))
	h, err := textproto.NewReader(r).ReadMIMEHeader()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	return read(h, b)
}

func TestRead(t *testing.T) {
	m, err := parse(t, "From: Me <me@example.org>\nNewsgroups: a.b\nSubject: =?utf-8?Q?Caf=C3=A9?=\nMessage-ID: <1@example.org>\nReferences: <a@b>\n <c@d>\nContent-Type: text/plain; charset=iso-8859-1; format=flowed\nContent-Transfer-Encoding: 8bit\n\nOl\xe9 \nyes\n")
	if err != nil || m.Subject != "Café" || m.Text != "Olé yes\n" || len(m.References) != 2 || m.Group != "a.b" || m.ID != "1@example.org" {
		t.Errorf("%+v %v", m, err)
	}
	if m, err = parse(t, "Newsgroups: a\n\nplain\n"); err != nil || m.Text != "plain\n" {
		t.Errorf("%+v %v", m, err)
	}
	const alt = "Newsgroups: a\nContent-Type: multipart/alternative; boundary=x\n\n--x\nContent-Type: text/plain\n\nhello\n--x\nContent-Type: text/html\n\n<b>hello</b>\n--x--\n"
	if m, err = parse(t, alt); err != nil || strings.TrimSpace(m.Text) != "hello" {
		t.Errorf("%+v %v", m, err)
	}
	if m, err = parse(t, strings.Replace(alt, "text/html", "image/png; name=\"a.png\"\nContent-Disposition: inline; filename=\"a.png\"\nPersonalSync-Part: 1/2 5 "+strings.Repeat("0", 64), 1)); err != nil || strings.TrimSpace(m.Text) != "hello" || len(m.Files) != 1 || m.Files[0].Name != "a.png" || m.Files[0].Part != 0 || !strings.Contains(string(m.Files[0].Data), "hello") {
		t.Errorf("%+v %v", m, err)
	}
	for _, bad := range []string{
		"Newsgroups: a,b\n\nx\n", "Subject: x\n\nx\n", "Newsgroups: a\nSupersedes: <a@b>\n\nx\n", "Newsgroups: a\nReferences: nonsense\n\nx\n",
		"Newsgroups: a\nContent-Type: text/html\n\n<b>x</b>\n", strings.Replace(alt, "text/html", "text/calendar", 1),
	} {
		if m, err := parse(t, bad); err == nil {
			t.Errorf("took %q: %+v", bad, m)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add([]byte("Newsgroups: a\r\nContent-Type: text/plain; format=flowed\r\n\r\nx \r\n>y\r\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		r := bufio.NewReader(bytes.NewReader(b))
		if h, err := textproto.NewReader(r).ReadMIMEHeader(); err == nil {
			rest, _ := io.ReadAll(r)
			read(h, rest)
		}
	})
}
