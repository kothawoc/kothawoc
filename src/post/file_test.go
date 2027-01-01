package post

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"

	"mime"
)

func noise(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func TestFiles(t *testing.T) {
	w := newWriter(t)
	long := strings.Repeat("\U0001F600;  \"x", 30) + ".jpeg"
	in := []File{{Name: "a b.png", Kind: "image/png", Data: noise(5000)}, {Name: "../../" + long, Kind: "image/jpeg; x=y", Data: noise(57)}, {Name: "note.txt", Kind: "text/plain", Data: []byte("hello\n")}, {Name: "", Kind: "message/rfc822", Data: nil}}
	p := w.post(t, Post{Group: "g", Subject: "s", Text: "See *this*", Files: in})
	if p.Text != "See *this*" || len(p.Files) != 4 || p.Follows() {
		t.Fatalf("%q %d files", p.Text, len(p.Files))
	}
	for i, f := range p.Files {
		if !bytes.Equal(f.Data, in[i].Data) || f.Size != int64(len(in[i].Data)) || f.Part != 0 {
			t.Error("changed", i, f.Name, f.Size)
		}
	}
	if p.Files[0].Name != "a b.png" || p.Files[0].Kind != "image/png" || p.Files[1].Kind != "image/jpeg" || !strings.HasSuffix(p.Files[1].Name, ".jpeg") || len([]rune(p.Files[1].Name)) != longName || p.Files[3].Name != "file" || p.Files[3].Kind != "application/octet-stream" {
		t.Errorf("%+q", []string{p.Files[0].Name, p.Files[1].Name, p.Files[1].Kind, p.Files[3].Name, p.Files[3].Kind})
	}
	for l := range bytes.SplitSeq(p.Raw, []byte("\r\n")) {
		if len(l) > 990 || bytes.ContainsAny(l, "\r\n") {
			t.Errorf("bad line of %d", len(l))
		}
	}
	// Any other program can read it.
	m, err := mail.ReadMessage(bytes.NewReader(p.Raw))
	if err != nil {
		t.Fatal(err)
	}
	_, x, _ := mime.ParseMediaType(m.Header.Get("Content-Type"))
	r := multipart.NewReader(m.Body, x["boundary"])
	r.NextPart()
	if f, err := r.NextPart(); err != nil || f.FileName() != "a b.png" {
		t.Error(err)
	}
	// Light keeps all but the content.
	l := p.Light()
	if l.Hash() != p.Hash() || l.Raw != nil || l.Files[0].Data != nil || l.Files[0].Size != 5000 || p.Files[0].Data == nil {
		t.Error("light")
	}
	if p := w.post(t, Post{Group: "g", Files: in[:1]}); p.Text != "" || len(p.Files) != 1 {
		t.Errorf("without text: %q", p.Text)
	}
	if _, err := New(Post{Group: "g", Text: strings.Repeat("x", MostText+1)}, w.key, w.s); err == nil {
		t.Error("too much text")
	}
}

func TestSpread(t *testing.T) {
	w := newWriter(t)
	const most = 100_000
	big, small, mid := noise(300_000), noise(20_000), noise(60_000)
	first, more, err := Spread(Post{Group: "g", Text: strings.Repeat("\u00e9", 1000), Files: []File{{Name: "v.mp4", Kind: "video/mp4", Data: big}, {Name: "s.jpg", Kind: "image/jpeg", Data: small}, {Name: "m.jpg", Kind: "image/jpeg", Data: mid}}}, most)
	if err != nil || len(first.Files) != 1 || first.Files[0].Name != "s.jpg" {
		t.Fatal(err, len(first.Files), len(more))
	}
	first = w.post(t, first)
	got := map[string][]byte{}
	for _, p := range more {
		p.References = append(p.References, first.ID)
		p = w.post(t, p)
		if len(p.Raw) > most || !p.Follows() || p.Text != "" {
			t.Errorf("%s: %d bytes", p.Subject, len(p.Raw))
		}
		f := p.Files[0]
		got[f.Sum] = append(got[f.Sum], f.Data...)
		if f.Name == "m.jpg" && (f.Part != 1 || f.Parts != 1 || p.Subject != "m.jpg (1/1)") {
			t.Errorf("%+v", p.Subject)
		}
	}
	if len(first.Raw) > most || len(got) != 2 {
		t.Error(len(first.Raw), len(got))
	}
	for _, b := range [][]byte{big, mid} {
		s := sha256.Sum256(b)
		if !bytes.Equal(got[hex.EncodeToString(s[:])], b) {
			t.Error("not the same")
		}
	}
	if _, _, err := Spread(Post{Files: []File{{Data: small}}}, 10_000); err == nil {
		t.Error("a group for text only")
	}
	if _, _, err := Spread(Post{Files: []File{{Data: make([]byte, 30_000_000)}}}, 60_000); err == nil {
		t.Error("far too many parts")
	}
	// The largest post is one post.
	first, more, err = Spread(Post{Group: "g", Text: "x", Files: []File{{Name: "x", Data: noise(24_000_000)}}}, Most)
	if err != nil || len(more) != 0 {
		t.Fatal(err, len(more))
	}
	if p := w.post(t, first); len(p.Files[0].Data) != 24_000_000 || len(p.Raw) > Most {
		t.Error("large", len(p.Raw))
	}
}
