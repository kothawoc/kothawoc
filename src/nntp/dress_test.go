package nntp

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message"

	"personalsync/identity"
	"personalsync/person"
	"personalsync/post"
)

func TestDress(t *testing.T) {
	who, err := person.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	key, err := person.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	s := person.Sign(who, identity.ID(person.Of(key)), false, time.Now())
	write := func(text string) []byte {
		p, err := post.New(post.Post{Group: "a.b", Subject: "S\u00fc\u00df", Name: "Zo\u00eb", Text: text}, key, s)
		if err != nil {
			t.Fatal(err)
		}
		return p.Raw
	}
	if raw := write("Just text.\n--\nme"); !bytes.Equal(dress(raw), raw) {
		t.Error("nothing to format, but changed")
	}
	const text = "# Walk\n\n.a **steep** one \u00e9 = <script>x</script>\n" + "--=_two-forms\n\n![p](https://example.org/p.png) " // with traps
	raw := write(text + strings.Repeat("long ", 400))
	got := dress(raw)
	for l := range strings.SplitSeq(string(got), "\r\n") {
		if len(l) > 990 || strings.ContainsAny(l, "\r\n") {
			t.Errorf("bad line of %d", len(l))
		}
	}
	old, _ := mail.ReadMessage(bytes.NewReader(raw))
	m, err := mail.ReadMessage(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range old.Header {
		if !strings.HasPrefix(k, "Content-") && strings.Join(m.Header[k], "|") != strings.Join(v, "|") {
			t.Error("changed", k)
		}
	}
	kind, x, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" || len(m.Header["Content-Type"]) != 1 || m.Header.Get("Content-Transfer-Encoding") != "" {
		t.Fatal(m.Header, err)
	}
	parts := multipart.NewReader(m.Body, x["boundary"])
	var bodies, kinds []string
	for {
		p, err := parts.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(p)
		if err != nil {
			t.Fatal(err)
		}
		bodies, kinds = append(bodies, string(b)), append(kinds, p.Header.Get("Content-Type"))
	}
	if len(bodies) != 3 || !strings.HasPrefix(kinds[0], "text/plain") || !strings.HasPrefix(kinds[1], "text/markdown") || !strings.HasPrefix(kinds[2], "text/html") {
		t.Fatal(kinds)
	}
	if s := strings.ReplaceAll(bodies[0], "\r\n", "\n"); !strings.HasPrefix(s, "Walk\n====\n\n.a steep one \u00e9 = <script>") {
		t.Errorf("%q", s[:80])
	}
	if s := strings.ReplaceAll(bodies[1], "\r\n", "\n"); !strings.HasPrefix(s, "# Walk\n\n.a **steep** one \u00e9 = <script>") {
		t.Errorf("%q", s[:80])
	}
	if h := bodies[2]; !strings.Contains(h, "<b>steep</b>") || strings.Contains(h, "<script") || strings.Contains(h, "<img") {
		t.Error(h)
	}
	// Files stay as they are, and the text is still in three forms.
	p, err := post.New(post.Post{Group: "a.b", Text: "a **b**", Files: []post.File{{Name: "x.jpg", Kind: "image/jpeg", Data: []byte("picture")}, {Name: "y.txt", Kind: "text/plain", Data: []byte("plain")}}}, key, s)
	if err != nil {
		t.Fatal(err)
	}
	seen := ""
	e, err := message.Read(bytes.NewReader(dress(p.Raw)))
	if err != nil {
		t.Fatal(err)
	}
	e.Walk(func(_ []int, x *message.Entity, _ error) error {
		k, _, _ := x.Header.ContentType()
		seen += k + " "
		if strings.HasPrefix(k, "multipart/") {
			return nil
		}
		if b, _ := io.ReadAll(x.Body); k == "image/jpeg" && string(b) != "picture" || k == "text/html" && !strings.Contains(string(b), "<b>b</b>") {
			t.Errorf("%s: %q", k, b)
		}
		return nil
	})
	if seen != "multipart/mixed multipart/alternative text/plain text/markdown text/html image/jpeg text/plain " {
		t.Error(seen)
	}
	a, err := split(got)
	if err != nil || a.Header.Get("Subject") == "" {
		t.Error(err)
	}
}
