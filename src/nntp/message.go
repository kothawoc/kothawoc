package nntp

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net/textproto"
	"strings"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset"
	mt "github.com/emersion/go-message/textproto"

	"personalsync/post"
)

// Message is what a program has written.
type Message struct {
	Group      string
	Subject    string
	Text       string
	Files      []post.File
	ID         string // that the program gave, or ""
	References []string
	Control    []string // the words of a control message
}

func newReader(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }

// read takes what counts from a post. The rest, such as the mail address and the
// name of the program, is not passed on.
func read(h textproto.MIMEHeader, body []byte) (m Message, err error) {
	m.Group = strings.TrimSpace(h.Get("Newsgroups"))
	if m.Control = strings.Fields(h.Get("Control")); len(m.Control) > 0 {
		m.Control[0] = strings.ToLower(m.Control[0])
	}
	if m.Group == "" || strings.ContainsAny(m.Group, ", \t") {
		return m, errors.New("a post has to be for one group")
	}
	if h.Get("Supersedes") != "" {
		return m, errors.New("a post cannot be replaced; delete it and write another")
	}
	if ids, ok := post.MessageIDs(h.Get("Message-Id")); ok && len(ids) == 1 {
		m.ID = ids[0]
	}
	var ok bool
	if m.References, ok = post.MessageIDs(h.Get("References")); !ok {
		return m, errors.New("the References cannot be read")
	}
	e, err := message.New(message.Header{Header: mt.HeaderFromMap(h)}, bytes.NewReader(body))
	if err != nil && !message.IsUnknownCharset(err) {
		return m, errors.New("the format of the post is not understood")
	}
	if m.Subject, err = e.Header.Text("Subject"); err != nil {
		m.Subject = h.Get("Subject")
	}
	html := false
	found := false
	err = e.Walk(func(_ []int, x *message.Entity, err error) error {
		if err != nil && !message.IsUnknownCharset(err) {
			return err
		}
		t, params, _ := x.Header.ContentType()
		if strings.HasPrefix(t, "multipart/") {
			return nil
		}
		if f, ok := post.ReadFile(x); ok {
			m.Files = append(m.Files, f)
			return nil
		}
		switch {
		case t != "text/plain" && t != "text/markdown" && t != "text/html" && t != "":
			return errors.New("that kind of text cannot be posted")
		case t == "text/html":
			html = true
		case found:
			return errors.New("only one text can be posted")
		default:
			b, err := io.ReadAll(x.Body)
			if err != nil {
				return errors.New("the text cannot be read")
			}
			found = true
			m.Text = strings.ReplaceAll(string(b), "\r\n", "\n")
			if strings.EqualFold(params["format"], "flowed") {
				m.Text = unflow(m.Text, strings.EqualFold(params["delsp"], "yes"))
			}
		}
		return nil
	})
	if err == nil && html && !found {
		err = errors.New("write in plain text, not HTML")
	}
	return m, err
}

// unflow joins the lines that a program has broken (RFC 3676).
func unflow(text string, delete bool) string {
	var out []string
	open, depth := false, 0 // whether the last line goes on, and how deep it is quoted
	for l := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		rest := strings.TrimLeft(l, ">")
		d := len(l) - len(rest)
		rest = strings.TrimPrefix(rest, " ")
		signature := rest == "-- "
		flows := strings.HasSuffix(rest, " ") && !signature
		if flows && delete {
			rest = rest[:len(rest)-1]
		}
		switch {
		case open && d == depth && !signature:
			out[len(out)-1] += rest
		case d > 0:
			out = append(out, strings.Repeat(">", d)+" "+rest)
		default:
			out = append(out, rest)
		}
		open, depth = flows, d
	}
	return strings.Join(out, "\n") + "\n"
}
