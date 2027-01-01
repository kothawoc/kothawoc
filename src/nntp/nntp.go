// Package nntp lets newsreaders on this device read and write in the groups that
// it carries.
package nntp

import (
	"crypto/subtle"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"time"

	lib "github.com/kothawoc/go-nntp"
	server "github.com/kothawoc/go-nntp/server"

	"personalsync/identity"
	"personalsync/news"
	"personalsync/post"
)

// User is the name to log in with.
const User = "me"

const (
	idle  = 30 * time.Minute
	login = time.Minute
	most  = 2 * post.Most // bytes for one command, with what is posted
)

// Server answers newsreaders.
type Server struct {
	Store *news.Store
	Self  identity.ID
	Log   *slog.Logger
	// Hidden says whether a post is not shown.
	Hidden func(*news.Entry) bool
	// Opened, if set, hears of each post whose text a program takes.
	Opened func(*news.Entry)
	// MayPost says whether the user can write in a group.
	MayPost func(news.Group) bool
	// Post publishes what a program has written.
	Post func(Message) error
}

// Serve answers until the listener is closed or done is, and then ends all
// connections.
func (s *Server) Serve(ln net.Listener, pass string, done <-chan struct{}) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	stop := make(chan struct{})
	defer close(stop)
	wg.Go(func() {
		select {
		case <-done:
		case <-stop:
		}
		ln.Close()
	})
	for {
		c, err := ln.Accept()
		if err != nil {
			select {
			case <-done:
				return nil
			default:
				return err
			}
		}
		wg.Go(func() {
			ended := make(chan struct{})
			defer close(ended)
			wg.Go(func() {
				select {
				case <-done:
				case <-stop:
				case <-ended:
				}
				c.Close()
			})
			b := &backend{s: s, pass: pass}
			srv := server.NewServer(b, nil)
			srv.Limit = most
			srv.Process(&conn{Conn: c, b: b}, nil)
		})
	}
}

// conn ends when nothing happens for long.
type conn struct {
	net.Conn
	b *backend
}

func (c *conn) Read(p []byte) (int, error) {
	d := idle
	if !c.b.in {
		d = login
	}
	c.SetReadDeadline(time.Now().Add(d))
	return c.Conn.Read(p)
}

func (c *conn) Write(p []byte) (int, error) {
	c.SetWriteDeadline(time.Now().Add(login))
	return c.Conn.Write(p)
}

// backend is for one connection, which has one goroutine.
type backend struct {
	s    *Server
	pass string
	in   bool
}

type session = map[string]string

func (b *backend) Authorized(session) bool { return b.in }

// AllowPost is what programs are told, some of them before they log in. Without
// that no command is answered.
func (b *backend) AllowPost(session) bool { return true }

func (b *backend) Authenticate(_ session, user, pass string) (server.Backend, error) {
	u := subtle.ConstantTimeCompare([]byte(user), []byte(User))
	if p := subtle.ConstantTimeCompare([]byte(pass), []byte(b.pass)); u&p != 1 || b.pass == "" {
		time.Sleep(time.Second)
		return nil, server.ErrAuthRejected
	}
	b.in = true
	return nil, nil
}

// entries are the posts that are shown, by number.
func (b *backend) entries(name string) []*news.Entry {
	var out []*news.Entry
	for _, e := range b.s.Store.Entries(name) {
		if !b.s.Hidden(e) {
			out = append(out, e)
		}
	}
	return out
}

func usable(g news.Group) bool { return g.Known && !g.Removed }

func (b *backend) group(g news.Group) *lib.Group {
	l := b.entries(g.Name)
	out := &lib.Group{Name: g.Name, Description: g.Settings.Title, Count: int64(len(l)), High: g.High, Low: g.High + 1, Posting: lib.PostingNotPermitted}
	if len(l) > 0 {
		out.Low = l[0].Num
	}
	if d := strings.TrimSpace(g.Settings.Description); d != "" {
		out.Description += ": " + d
	}
	if b.s.MayPost(g) {
		out.Posting = lib.PostingPermitted
	}
	return out
}

func (b *backend) groups(f func(news.Group) bool) (<-chan *lib.Group, error) {
	ch := make(chan *lib.Group)
	go func() {
		defer close(ch)
		for _, g := range b.s.Store.Groups() {
			if usable(g) && f(g) {
				ch <- b.group(g)
			}
		}
	}()
	return ch, nil
}

func (b *backend) ListGroups(session) (<-chan *lib.Group, error) {
	return b.groups(func(news.Group) bool { return true })
}

func (b *backend) NewGroups(_ session, since time.Time) (<-chan *lib.Group, error) {
	return b.groups(func(g news.Group) bool { return !g.Changed.Before(since) })
}

func (b *backend) GetGroup(_ session, name string) (*lib.Group, error) {
	g, ok := b.s.Store.Group(name)
	if !ok || !usable(g) {
		return nil, server.ErrNoSuchGroup
	}
	return b.group(g), nil
}

func (b *backend) GetArticles(_ session, g *lib.Group, from, to int64) (<-chan server.NumberedArticle, error) {
	ch := make(chan server.NumberedArticle)
	go func() {
		defer close(ch)
		for _, e := range b.entries(g.Name) {
			if e.Num >= from && e.Num <= to {
				ch <- server.NumberedArticle{Num: e.Num, Article: overview(e), Partial: true}
			}
		}
	}()
	return ch, nil
}

// overview is what the index has about a post, as its header says it.
func overview(e *news.Entry) *lib.Article {
	h := textproto.MIMEHeader{}
	h.Set("Subject", post.Subject(e.Subject))
	h.Set("From", post.From(e.Name, e.Author))
	h.Set("Date", post.Date(e.Date))
	h.Set("Message-Id", "<"+e.ID+">")
	if len(e.Refs) > 0 {
		h.Set("References", "<"+strings.Join(e.Refs, "> <")+">")
	}
	return &lib.Article{Header: h, Bytes: int(e.Size), Lines: -1}
}

func (b *backend) GetArticle(_ session, g *lib.Group, number string) (*lib.Article, error) {
	n, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		return nil, server.ErrSyntax
	}
	for _, e := range b.entries(g.Name) {
		if e.Num == n {
			return b.article(e, server.ErrInvalidArticleNumber)
		}
	}
	return nil, server.ErrInvalidArticleNumber
}

func (b *backend) GetArticleWithNoGroup(_ session, id string) (*lib.Article, error) {
	id = strings.TrimSuffix(strings.TrimPrefix(id, "<"), ">")
	for _, e := range b.s.Store.ByID(id) {
		if g, ok := b.s.Store.Group(e.Group); ok && usable(g) && e.Control == "" && !b.s.Hidden(e) {
			return b.article(e, server.ErrInvalidMessageID)
		}
	}
	return nil, server.ErrInvalidMessageID
}

func (b *backend) article(e *news.Entry, missing error) (*lib.Article, error) {
	raw, err := b.s.Store.Outgoing(e.Key, b.s.Self)
	if err != nil {
		return nil, missing // deleted just now
	}
	a, err := split(dress(raw))
	if err != nil {
		b.s.Log.Warn("cannot show a post", "err", err)
		return nil, missing
	}
	if b.s.Opened != nil {
		a.Body = &opened{a.Body, func() { b.s.Opened(e) }}
	}
	return a, nil
}

// opened calls f once it is read from. That does not happen if only the header is
// wanted.
type opened struct {
	io.Reader
	f func()
}

func (o *opened) Read(b []byte) (int, error) {
	if o.f != nil {
		o.f()
		o.f = nil
	}
	return o.Reader.Read(b)
}

func split(raw []byte) (*lib.Article, error) {
	head, body, ok := strings.Cut(string(raw), "\r\n\r\n")
	if !ok {
		return nil, errors.New("the post has no end of its header")
	}
	head += "\r\n"
	h, err := textproto.NewReader(newReader(head + "\r\n")).ReadMIMEHeader()
	if err != nil {
		return nil, err
	}
	return &lib.Article{Header: h, Head: []byte(head), Body: strings.NewReader(body), Bytes: len(raw), Lines: strings.Count(body, "\n")}, nil
}

func (b *backend) Post(_ session, a *lib.Article) error {
	body, err := io.ReadAll(a.Body)
	if err != nil {
		return server.ErrPostingFailed
	}
	m, err := read(a.Header, body)
	if err == nil {
		err = b.s.Post(m)
	}
	if err != nil {
		b.s.Log.Info("a program could not post", "err", err)
		// Programs show this text.
		return &server.NNTPError{Code: 441, Msg: strings.Map(func(r rune) rune {
			if r < ' ' {
				return ' '
			}
			return r
		}, err.Error())}
	}
	return nil
}
