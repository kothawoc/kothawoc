package app

import (
	"errors"
	"net"
	"strings"
	"time"

	"personalsync/news"
	"personalsync/nntp"
	"personalsync/post"
)

// keepSent is how long a program can send the same post again without it being
// there twice, as after a lost connection.
const keepSent = time.Hour

func (a *App) serveNews(p *part, ln net.Listener) error {
	s := &nntp.Server{
		Store: a.news, Self: a.Profile.ID, Log: a.log, Post: a.postFromProgram, Opened: a.openedByProgram,
		Hidden: func(e *news.Entry) bool { return a.ignores(e.Author) },
		MayPost: func(g news.Group) bool {
			me, ok := a.group.Person()
			if !ok || !a.group.Certified() {
				return false
			}
			yes, _ := g.MayPost(me)
			return yes
		},
	}
	return s.Serve(ln, a.pass, p.ctx.Done())
}

// A program that takes this many posts faster than somebody could read them is only
// storing them.
const (
	fewPosts  = 3
	fastReads = 500 * time.Millisecond // from one to the next, on average
)

var readPause = 2 * time.Second // changed by tests

// openedByProgram counts a post as read once a newsreader has opened it. There is no
// way in NNTP to tell the newsreader what was read here.
func (a *App) openedByProgram(e *news.Entry) {
	a.mu.Lock()
	now := time.Now()
	if len(a.openedPosts) == 0 {
		a.openedFirst = now
	}
	a.openedPosts, a.openedLast = append(a.openedPosts, e), now
	a.mu.Unlock()
	a.soon("opened posts", a.countOpened)
}

func (a *App) countOpened() {
	for { // until there is a pause
		a.mu.Lock()
		rest := readPause - time.Since(a.openedLast)
		a.mu.Unlock()
		if rest <= 0 {
			break
		}
		if !sleep(a.ctx, rest) {
			return
		}
	}
	a.mu.Lock()
	list, took := a.openedPosts, a.openedLast.Sub(a.openedFirst)
	a.openedPosts = nil
	a.mu.Unlock()
	if n := len(list); n == 0 || n > fewPosts && took < time.Duration(n-1)*fastReads {
		return
	}
	groups := map[string][]string{}
	for _, e := range list {
		if m := a.mineOf(e.Group); !m.hasRead(e) {
			groups[e.Group] = append(groups[e.Group], e.Key)
		}
	}
	for g, keys := range groups {
		if err := a.readPosts(g, keys); err != nil {
			a.log.Warn("cannot note posts as read", "err", err)
		}
	}
	if len(groups) > 0 {
		a.changed()
	}
}

// postFromProgram publishes what was written in a newsreader. The post gets an ID
// of ours, as that of the program may show the user's mail address.
func (a *App) postFromProgram(m nntp.Message) error {
	a.sentMu.Lock()
	defer a.sentMu.Unlock()
	for id, at := range a.sentIDs {
		if time.Since(at) > keepSent {
			delete(a.sentIDs, id)
		}
	}
	if _, again := a.sentIDs[m.ID]; again && m.ID != "" {
		return nil
	}
	if err := a.takeFromProgram(m); err != nil {
		return err
	}
	if m.ID != "" {
		a.sentIDs[m.ID] = time.Now()
	}
	return nil
}

func (a *App) takeFromProgram(m nntp.Message) error {
	if len(m.Control) > 0 {
		return a.controlFromProgram(m)
	}
	if g, here := a.news.Group(m.Group); !here || !g.Known || g.Removed {
		return errors.New("there is no such group here")
	}
	for i, f := range m.Files {
		m.Files[i] = attachment(f.Name, f.Data)
	}
	_, err := a.publishAll(post.Post{Group: m.Group, Subject: clean(m.Subject, 200, false), Text: m.Text, References: m.References, Files: m.Files})
	return err
}

func (a *App) controlFromProgram(m nntp.Message) error {
	arg := ""
	if len(m.Control) > 1 {
		arg = m.Control[1]
	}
	switch m.Control[0] {
	case "cancel":
		ids, ok := post.MessageIDs(arg)
		if !ok || len(ids) != 1 {
			return errors.New("which post?")
		}
		err := errors.New("that post is gone")
		for _, e := range a.news.Find(m.Group, ids[0]) {
			if err = a.deletePost(m.Group, e.Key); err == nil {
				return nil
			}
		}
		return err
	case "newgroup":
		if arg == "" {
			return errors.New("which group?")
		}
		r := Request{Name: strings.TrimSpace(m.Subject), Kind: news.Public}
		// The owner's name is added to that of the group.
		if s := strings.ToLower(r.Name); s == "" || strings.HasPrefix(s, "cmsg ") || strings.HasPrefix(s, "newgroup ") {
			r.Name = arg
		}
		if len(m.Control) > 2 && strings.EqualFold(m.Control[2], "moderated") {
			r.Posting = news.Replies
		}
		_, err := a.createGroup(r)
		return err
	case "rmgroup":
		return a.removeGroup(arg)
	}
	return errors.New("this control message is not possible")
}
