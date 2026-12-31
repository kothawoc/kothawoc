package nntp

import (
	"mime/quotedprintable"
	"strings"

	"personalsync/markdown"
	"personalsync/post"
)

// boundary cannot be in quoted-printable text, where "=" has two digits after it.
const boundary = "=_two-forms"

// dress shows a post that is written in Markdown, which most newsreaders do not
// know, also as plain text and in HTML. Only newsreaders get that: what is stored and passed on to others stays as its
// author signed it.
func dress(raw []byte) []byte {
	p, err := post.Parse(raw)
	if err != nil {
		return raw
	}
	rich, _ := markdown.Render(p.Text)
	head, _, ok := strings.Cut(string(raw), "\r\n\r\n")
	if rich == "" || !ok {
		return raw
	}
	var b strings.Builder
	skip := false
	for l := range strings.SplitSeq(head, "\r\n") {
		if l == "" || l[0] != ' ' && l[0] != '\t' { // else it goes on with the line before
			name, _, _ := strings.Cut(strings.ToLower(l), ":")
			skip = name == "content-type" || name == "content-transfer-encoding"
		}
		if !skip {
			b.WriteString(l + "\r\n")
		}
	}
	b.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n\r\n")
	part := func(kind, s string) {
		b.WriteString("--" + boundary + "\r\nContent-Type: " + kind + "\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
		w := quotedprintable.NewWriter(&b)
		w.Write([]byte(s))
		w.Close()
		b.WriteString("\r\n")
	}
	part("text/plain; charset=utf-8", markdown.Text(p.Text))
	part("text/markdown; charset=utf-8", p.Text) // as it was written
	part("text/html; charset=utf-8", "<!DOCTYPE html>\n<html><body>"+rich+"</body></html>\n")
	b.WriteString("--" + boundary + "--\r\n")
	return []byte(b.String())
}
