// Package post makes and reads the messages of groups and conversations. They
// are articles of netnews (RFC 5536), signed by the device they were written on,
// and each brings the statement that says whose device that is.
package post

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	netmail "net/mail"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // for programs that do not use UTF-8

	"personalsync/identity"
	"personalsync/mail/sign"
	"personalsync/person"
)

const (
	// Domain is that of the addresses in From. It is reserved for addresses that
	// never work, so an answer sent there by mistake reaches nobody.
	Domain = "personalsync.invalid"
	// Most is the size of the largest post, in bytes. Larger files are split.
	Most = 32 << 20
	// mostReferences is how many are kept; the first one, and the last ones.
	mostReferences = 20
	longestID      = 250 // RFC 5536
	deepest        = 20  // parts in parts; each one takes longer to read than the one around it
)

// Post is one article.
type Post struct {
	Group      string
	ID         string   // the Message-ID, without <>. It only counts together with Author.
	References []string // the same, of what it answers, the first one first
	Control    string   // such as "cancel <id>"; "" for an ordinary post
	Subject    string
	Date       time.Time
	Name       string // that the author gave
	Text       string
	Card       string // a vCard with a contact, if one was sent; Text says the same
	Files      []File

	Author    person.ID
	Device    identity.ID
	Statement person.Statement

	Raw  []byte // as it is stored and passed on
	hash string // if Raw was left out
}

// New makes and signs a post. It uses what the first group of fields has, and
// chooses ID and Date if they are missing.
func New(p Post, key ed25519.PrivateKey, s person.Statement) (Post, error) {
	if p.Date.IsZero() {
		p.Date = time.Now()
	}
	if p.ID == "" {
		// It starts with the exact time, so that posts of the same second can be
		// put in order. Date has no fractions.
		p.ID = fmt.Sprintf("%011s.%s@%s", strconv.FormatInt(p.Date.UnixMicro(), 36), strings.ToLower(rand.Text()), s.Person)
	}
	if strings.TrimSpace(p.Text) == "" && p.Control == "" && len(p.Files) == 0 {
		return p, errors.New("there is nothing in it")
	}
	if len(p.Text) > MostText {
		return p, errors.New("the text is too long")
	}
	if n := len(p.References); n > mostReferences {
		p.References = append(p.References[:1:1], p.References[n-mostReferences+1:]...)
	}
	var b bytes.Buffer
	field := func(name, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s: %s\r\n", name, value)
		}
	}
	field("From", fold(From(p.Name, s.Person)))
	field("Newsgroups", p.Group)
	field("Subject", fold(Subject(p.Subject)))
	field("Date", Date(p.Date))
	field("Message-ID", "<"+p.ID+">")
	if len(p.References) > 0 {
		field("References", "<"+strings.Join(p.References, ">\r\n <")+">")
	}
	field("Control", p.Control)
	field("MIME-Version", "1.0")
	several := p.Card != "" || len(p.Files) > 0
	part := func(kind, text string) {
		field("Content-Type", kind+"; charset=utf-8")
		field("Content-Transfer-Encoding", "quoted-printable")
		if kind == "text/plain" && !several {
			field(sign.StatementField, s.String())
		}
		b.WriteString("\r\n")
		q := quotedprintable.NewWriter(&b)
		io.WriteString(q, strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n"))
		q.Close()
		b.WriteString("\r\n")
	}
	if !several {
		part("text/plain", p.Text)
	} else {
		between := rand.Text()
		field("Content-Type", "multipart/mixed; boundary="+between)
		field(sign.StatementField, s.String())
		b.WriteString("\r\n--" + between + "\r\n")
		part("text/plain", p.Text)
		if p.Card != "" {
			b.WriteString("--" + between + "\r\n")
			part("text/vcard", p.Card)
		}
		for _, f := range p.Files {
			b.WriteString("--" + between + "\r\n")
			f.write(&b)
		}
		b.WriteString("--" + between + "--\r\n")
	}
	raw, err := sign.SignPost(b.Bytes(), key)
	if err != nil {
		return p, err
	}
	return Parse(raw) // so that nothing is sent that others refuse
}

// fold puts long encoded text on several lines, as lines have a limit.
// From, Subject and Date are what those header fields say, on one line.
func From(name string, id person.ID) string {
	return (&netmail.Address{Name: line(name), Address: id.String() + "@" + Domain}).String()
}

func Subject(s string) string {
	if s = line(s); s == "" {
		s = "(no subject)" // the standard wants one
	}
	return mime.QEncoding.Encode("utf-8", s)
}

// Date does not tell where in the world the author is.
func Date(t time.Time) string { return t.UTC().Format(time.RFC1123Z) }

func fold(s string) string { return strings.ReplaceAll(s, "?= =?", "?=\r\n =?") }

// line is text without anything that moves or hides other text.
func line(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == utf8.RuneError, unicode.Is(unicode.Cf, r) && r != '\u200d' && r != '\u200c':
			return -1
		case unicode.IsControl(r), unicode.IsSpace(r):
			return ' '
		}
		return r
	}, s))
}

// lines is line for text of several lines.
func lines(s string) string {
	list := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range list {
		list[i] = strings.TrimRight(strings.Map(func(r rune) rune {
			if r == '\t' {
				return r
			}
			if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200d' && r != '\u200c' {
				return -1
			}
			return r
		}, l), " \t\r")
	}
	return strings.TrimRight(strings.Join(list, "\n"), "\n")
}

// Parse reads a post and checks it: the signature, that the statement is about
// the device that signed, and that From is that person. Whether the device was
// removed since, and what the author may do, is for the caller to find out.
func Parse(raw []byte) (p Post, err error) {
	if len(raw) > Most {
		return p, errors.New("the post is too large")
	}
	device, _, err := sign.CheckPost(raw)
	if err != nil {
		return p, err
	}
	e, err := message.Read(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err) {
		return p, err
	}
	h := e.Header
	p = Post{Device: device, Raw: raw, Group: strings.TrimSpace(h.Get("Newsgroups")), Control: strings.TrimSpace(h.Get("Control"))}
	if p.Statement, err = person.ParseStatement(strings.TrimSpace(h.Get(sign.StatementField))); err != nil {
		return p, err
	}
	if p.Statement.Device != device || p.Statement.Removed {
		return p, errors.New("the post was signed by a device of nobody")
	}
	p.Author = p.Statement.Person
	from, err := (&netmail.AddressParser{WordDecoder: &mime.WordDecoder{CharsetReader: message.CharsetReader}}).ParseList(h.Get("From"))
	if err != nil || len(from) != 1 || !strings.EqualFold(from[0].Address, p.Author.String()+"@"+Domain) {
		return p, errors.New("the post is from somebody else than it says")
	}
	p.Name = line(from[0].Name)
	if p.Group == "" || strings.ContainsAny(p.Group, ", \t") {
		return p, errors.New("the post is not for one group")
	}
	ids, ok := MessageIDs(h.Get("Message-ID"))
	if !ok || len(ids) != 1 {
		return p, errors.New("the post has no usable Message-ID")
	}
	p.ID = ids[0]
	if p.References, ok = MessageIDs(h.Get("References")); !ok || len(p.References) > 100 {
		return p, errors.New("the post has unusable references")
	}
	if p.Date, err = netmail.ParseDate(h.Get("Date")); err != nil {
		return p, errors.New("the post has no usable date")
	}
	p.Date = p.Date.UTC()
	if p.Subject, err = h.Text("Subject"); err != nil {
		p.Subject = h.Get("Subject")
	}
	p.Subject = line(p.Subject)
	p.contents(e)
	return p, nil
}

// contents finds what to show: the first plain text, a contact, and files.
func (p *Post) contents(e *message.Entity) {
	found := false
	e.Walk(func(at []int, x *message.Entity, err error) error {
		if x == nil {
			return nil
		}
		if len(at) > deepest {
			return errors.New("too many parts in parts") // what was found until here is shown
		}
		t, params, _ := x.Header.ContentType()
		_, how, _ := x.Header.ContentDisposition()
		named := how["filename"] != "" || params["name"] != ""
		switch {
		case !named && p.Card == "" && t == "text/vcard":
			b, _ := io.ReadAll(io.LimitReader(x.Body, MostText))
			p.Card = strings.ToValidUTF8(string(b), "\ufffd")
		case !named && !found && (t == "text/plain" || t == "text/markdown"):
			b, _ := io.ReadAll(io.LimitReader(x.Body, MostText))
			p.Text, found = lines(strings.ToValidUTF8(string(b), "\ufffd")), true
		case len(p.Files) < MostFiles:
			if f, ok := readFile(x); ok {
				p.Files = append(p.Files, f)
			}
		}
		return nil
	})
	if !found && len(p.Files) == 0 {
		p.Text = "(This has no text that can be shown.)"
	}
}

// MessageIDs reads IDs in angle brackets.
func MessageIDs(s string) (out []string, ok bool) {
	for _, f := range strings.Fields(strings.ReplaceAll(s, "><", "> <")) {
		id, a := strings.CutPrefix(f, "<")
		id, b := strings.CutSuffix(id, ">")
		if !a || !b || !validID(id) {
			return nil, false
		}
		out = append(out, id)
	}
	return out, true
}

func validID(id string) bool {
	left, right, ok := strings.Cut(id, "@")
	return ok && left != "" && right != "" && len(id) <= longestID &&
		!strings.ContainsFunc(id, func(r rune) bool { return r <= ' ' || r > '~' || r == '<' || r == '>' })
}

// Cancels returns the ID of the post that this one deletes, if it does.
func (p Post) Cancels() (id string, ok bool) {
	f := strings.Fields(p.Control)
	if len(f) != 2 || !strings.EqualFold(f[0], "cancel") {
		return "", false
	}
	ids, ok := MessageIDs(f[1])
	if !ok || len(ids) != 1 {
		return "", false
	}
	return ids[0], true
}

// Hash names a post by its content, so that one name is never for two posts.
func (p Post) Hash() string {
	if p.hash != "" {
		return p.hash
	}
	h := sha256.Sum256(p.Raw)
	return hex.EncodeToString(h[:16])
}

// Conversation is the name of the group that two people have for themselves. It
// is the same for both.
func Conversation(a, b person.ID) string {
	l := []string{a.String(), b.String()}
	slices.Sort(l)
	h := sha256.Sum256([]byte("personalsync conversation v1\n" + l[0] + "\n" + l[1]))
	return "talk." + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(h[:]))
}
