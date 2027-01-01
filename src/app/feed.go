package app

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"personalsync/identity"
	"personalsync/markdown"
	"personalsync/news"
	"personalsync/person"
	"personalsync/post"
)

// Posts as the user sees them: in threads, without those of ignored people.

const mostThreads = 100

// PostInfo is a post in a thread.
type PostInfo struct {
	Key        string     `json:"key"`
	Group      string     `json:"group"`
	GroupTitle string     `json:"groupTitle"`
	Author     string     `json:"author"`
	AuthorName string     `json:"authorName"`
	Known      bool       `json:"known"` // the author is in the address book, or the user
	Mine       bool       `json:"mine"`
	Subject    string     `json:"subject"`
	Text       string     `json:"text"`
	Rich       string     `json:"rich,omitempty"`  // with formatting for Qt, if there is any
	Plain      string     `json:"plain,omitempty"` // then also without its marks
	Time       time.Time  `json:"time"`
	Depth      int        `json:"depth"` // 0 for the first of a thread
	Read       bool       `json:"read"`
	MayDelete  bool       `json:"mayDelete"`
	Way        []string   `json:"way"` // devices that it came through, the last one first
	Files      []FileInfo `json:"files"`
}

// Thread is a post with how much there is below it.
type Thread struct {
	PostInfo
	Answers int       `json:"answers"`
	Unread  int       `json:"unread"`
	Last    time.Time `json:"last"`
}

// authorName is the name in the address book. Others can call themselves what
// they like, so theirs is marked by PostInfo.Known.
func (a *App) authorName(id person.ID, said string) string {
	if c, ok := a.contacts()[id]; ok && c.name != "" {
		return c.name
	}
	return cmp.Or(clean(said, 60, false), "unknown person "+id.String()[:8])
}

func (a *App) ignores(id person.ID) bool { return a.persons.Get(id).Link.Ignored }

// tree sorts the posts of a group into threads. Only what is needed is read.
type tree struct {
	byKey    map[string]*news.Entry
	children map[string][]*news.Entry // by key; "" for the first ones
	follow   map[string][]*news.Entry // those that only bring files, by the post they belong to
}

func (a *App) treeOf(list []*news.Entry) tree {
	t := tree{byKey: map[string]*news.Entry{}, children: map[string][]*news.Entry{}, follow: map[string][]*news.Entry{}}
	byID := map[string]*news.Entry{}
	slices.SortStableFunc(list, func(x, y *news.Entry) int { return cmp.Or(x.Date.Compare(y.Date), cmp.Compare(x.ID, y.ID)) })
	for _, e := range list {
		if a.ignores(e.Author) {
			continue
		}
		if e.Follows {
			if n := len(e.Refs); n > 0 {
				k := cancelKey(e.Author, e.Refs[n-1])
				t.follow[k] = append(t.follow[k], e)
			}
			continue
		}
		t.byKey[e.Key] = e
		parent := ""
		// The nearest one that is here. Only earlier ones count, so there are no circles.
		for _, id := range slices.Backward(e.Refs) {
			if p := byID[id]; p != nil {
				parent = p.Key
				break
			}
		}
		t.children[parent] = append(t.children[parent], e)
		if byID[e.ID] == nil {
			byID[e.ID] = e
		}
	}
	return t
}

func (t tree) walk(e *news.Entry, depth int, f func(*news.Entry, int)) {
	f(e, depth)
	for _, x := range t.children[e.Key] {
		t.walk(x, depth+1, f)
	}
}

func (a *App) hop(s string) string {
	d, err := identity.ParseOnion(s + ".onion")
	if err != nil {
		return s // a mark, such as .POSTED
	}
	if d == a.Profile.ID {
		return a.Profile.Name()
	}
	if a.Profile.Trusted(d) {
		return DeviceName(a.Profile, d)
	}
	for id, p := range a.persons.All() {
		if p.Has(d) {
			return a.personName(id)
		}
	}
	return s[:8]
}

func (a *App) postInfo(e *news.Entry, text string, files []attached, g news.Group, m mine, depth int) PostInfo {
	me, _ := a.group.Person()
	_, known := a.contacts()[e.Author]
	p := PostInfo{
		Key: e.Key, Group: e.Group, GroupTitle: cmp.Or(clean(g.Settings.Title, 100, false), e.Group), Author: e.Author.String(), AuthorName: a.authorName(e.Author, e.Name),
		Known: known, Mine: e.Author == me, Subject: e.Subject, Text: text, Time: e.Date, Depth: depth,
		Read: e.Author == me || m.hasRead(e), MayDelete: e.Author == me || g.Owner == me, Way: []string{}, Files: infos(files),
	}
	p.Rich, p.Plain = markdown.Render(text)
	for _, h := range e.Path {
		if h != ".POSTED" {
			p.Way = append(p.Way, a.hop(h))
		}
	}
	return p
}

// threads are the newest ones of some groups.
func (a *App) threads(groups []news.Group) []Thread {
	type thread struct {
		first           *news.Entry
		g               news.Group
		m               mine
		answers, unread int
		follow          []*news.Entry
		last            time.Time
	}
	me, _ := a.group.Person()
	var all []thread
	for _, g := range groups {
		m := a.mineOf(g.Name)
		t := a.treeOf(a.news.Entries(g.Name))
		for _, e := range t.children[""] {
			x := thread{first: e, g: g, m: m, answers: -1, follow: t.follow[cancelKey(e.Author, e.ID)]}
			t.walk(e, 0, func(e *news.Entry, _ int) {
				x.answers++
				if e.Author != me && !m.hasRead(e) {
					x.unread++
				}
				if e.Date.After(x.last) {
					x.last = e.Date
				}
			})
			all = append(all, x)
		}
	}
	slices.SortFunc(all, func(x, y thread) int { return cmp.Or(y.last.Compare(x.last), cmp.Compare(x.first.Key, y.first.Key)) })
	out := []Thread{}
	for _, x := range all[:min(len(all), mostThreads)] {
		out = append(out, Thread{PostInfo: a.postInfo(x.first, clean(a.lightPost(x.first.Key).Text, 2000, true), a.filesOf(x.first, x.follow), x.g, x.m, 0), Answers: x.answers, Unread: x.unread, Last: x.last})
	}
	return out
}

func (a *App) feed() []Thread {
	return a.threads(slices.DeleteFunc(a.news.Groups(), func(g news.Group) bool { return !a.mineOf(g.Name).Subscribed }))
}

// groupThreads also looks into groups that are not on this device.
func (a *App) groupThreads(name string) ([]Thread, error) {
	if g, here := a.news.Group(name); here {
		return a.threads([]news.Group{g}), nil
	}
	list, err := a.newest(name)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	f := a.found[name]
	a.mu.Unlock()
	if f == nil {
		return nil, errors.New("that group is gone")
	}
	out := []Thread{}
	for _, p := range list {
		if a.ignores(p.Author) {
			continue
		}
		e := &news.Entry{Group: p.Group, Key: news.KeyOf(p), ID: p.ID, Author: p.Author, Name: p.Name, Subject: p.Subject, Date: p.Date}
		files := gather("", p.Files, nil, nil)
		for n := range files {
			files[n].Ref, files[n].Have = "", 0 // only for who has the group
		}
		i := a.postInfo(e, p.Text, files, f.Group, mine{}, 0)
		i.MayDelete, i.Read = false, true
		out = append(out, Thread{PostInfo: i, Last: p.Date})
	}
	return out, nil
}

// thread is one with all answers, in the order to show them.
func (a *App) thread(name, key string) ([]PostInfo, error) {
	g, ok := a.news.Group(name)
	t := a.treeOf(a.news.Entries(name))
	e := t.byKey[key]
	if !ok || e == nil {
		return nil, errors.New("that post is gone")
	}
	m := a.mineOf(name)
	out := []PostInfo{}
	t.walk(e, 0, func(e *news.Entry, depth int) {
		out = append(out, a.postInfo(e, a.lightPost(e.Key).Text, a.filesOf(e, t.follow[cancelKey(e.Author, e.ID)]), g, m, depth))
	})
	return out, nil
}

// write posts in a group. answers is the key of a post, or "".
func (a *App) write(group, subject, text, answers string, files []post.File) (string, error) {
	p := post.Post{Group: group, Subject: clean(subject, 200, false), Text: text, Files: files}
	if _, here := a.news.Group(group); !here {
		return "", errors.New("subscribe to the group first")
	}
	if answers != "" {
		to, ok := a.news.Get(answers)
		if !ok || to.Group != group {
			return "", errors.New("that post is gone")
		}
		p.References = append(slices.Clone(to.Refs), to.ID)
		if p.Subject == "" {
			p.Subject = to.Subject
			if !strings.HasPrefix(strings.ToLower(p.Subject), "re:") {
				p.Subject = "Re: " + p.Subject
			}
		}
	}
	if p.Subject == "" {
		first, _, _ := strings.Cut(brief(&p), "\n")
		p.Subject = clean(first, 70, false)
	}
	return a.publishAll(p)
}

// publishAll posts what may need several posts, because of its files.
func (a *App) publishAll(p post.Post) (string, error) {
	g, _ := a.news.Group(p.Group)
	first, more, err := post.Spread(p, g.Settings.Most)
	if err != nil {
		return "", err
	}
	key, err := a.publish(first)
	if err != nil || len(more) == 0 {
		return key, err
	}
	e, ok := a.news.Get(key)
	for _, x := range more {
		if !ok {
			return "", errors.New("the post is gone")
		}
		x.References = append(slices.Clone(e.Refs), e.ID)
		if _, err := a.publish(x); err != nil {
			a.deletePost(p.Group, key) // half of it is of no use
			return "", err
		}
	}
	return key, nil
}

func (a *App) deletePost(group, key string) error {
	e, ok := a.news.Get(key)
	if !ok || e.Group != group {
		return errors.New("that post is gone")
	}
	g, _ := a.news.Group(group)
	if me, _ := a.group.Person(); e.Author != me && g.Owner != me {
		return errors.New("only who wrote a post, or the owner of the group, can delete it")
	}
	var errs []error
	for _, x := range append(a.followers(e), e) {
		_, err := a.publish(post.Post{Group: group, Control: "cancel <" + x.ID + ">", Subject: "cmsg cancel <" + x.ID + ">"})
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// readPosts notes posts as read, or all of a group.
func (a *App) readPosts(group string, keys []string) error {
	entries := a.news.Entries(group)
	return a.changeMine(group, func(m *mine) {
		if len(keys) == 0 {
			for _, e := range entries {
				keys = append(keys, e.Key)
			}
		}
		var read []*news.Entry
		here := map[string]bool{}
		for _, e := range entries {
			here[e.Key] = true
			if e.Date.After(m.Before) && (slices.Contains(keys, e.Key) || slices.Contains(m.Read, e.Key)) {
				read = append(read, e)
			}
		}
		slices.SortFunc(read, func(x, y *news.Entry) int { return x.Date.Compare(y.Date) })
		if n := len(read) - mostReadKeys; n > 0 {
			m.Before = read[n-1].Date // earlier ones count as read, so that the list stays short
			read = read[n:]
		}
		// Another device may have more posts than this one.
		m.Read = slices.DeleteFunc(m.Read, func(k string) bool { return here[k] })
		m.Read = m.Read[max(0, len(m.Read)+len(read)-mostReadKeys):]
		for _, e := range read {
			m.Read = append(m.Read, e.Key)
		}
	})
}

// tellNews notifies of answers to the user's posts, and of groups where they want that.
func (a *App) tellNews() {
	list, last := a.news.After(a.seenNews)
	a.seenNews = last
	if a.o.Notify == nil {
		return
	}
	me, _ := a.group.Person()
	for _, e := range list {
		m := a.mineOf(e.Group)
		if e.Author == me || e.Follows || !m.Subscribed || m.hasRead(e) || a.ignores(e.Author) || time.Since(e.Date) > 7*24*time.Hour {
			continue
		}
		answer := len(e.Refs) > 0 && slices.ContainsFunc(a.news.Find(e.Group, e.Refs[len(e.Refs)-1]), func(x *news.Entry) bool { return x.Author == me })
		if !answer && !m.Notify {
			continue
		}
		g, _ := a.news.Group(e.Group)
		title := fmt.Sprintf("%s in %s", a.authorName(e.Author, e.Name), clean(g.Settings.Title, 60, false))
		a.o.Notify(Note{ID: "post " + e.Group, Quote: true, Title: title, Text: clean(brief(new(a.lightPost(e.Key))), 300, true)})
	}
}

func init() {
	key := func(k string, err error) (any, error) { return map[string]string{"id": k}, err }
	for name, f := range map[string]func(*App, Request) (any, error){
		"feed":         func(a *App, r Request) (any, error) { return a.feed(), nil },
		"group.browse": func(a *App, r Request) (any, error) { return a.browse(), nil },
		"group.posts":  func(a *App, r Request) (any, error) { return a.groupThreads(r.ID) },
		"group.thread": func(a *App, r Request) (any, error) { return a.thread(r.ID, r.Key) },
		"group.create": func(a *App, r Request) (any, error) { return key(a.createGroup(r)) },
		"group.post": func(a *App, r Request) (any, error) {
			files, err := a.attach(r.Files)
			if err != nil {
				return nil, err
			}
			return key(a.write(r.ID, r.Name, r.Text, r.Key, files))
		},
		"group.change":    does(func(a *App, r Request) error { return a.changeGroup(r) }),
		"group.remove":    does(func(a *App, r Request) error { return a.removeGroup(r.ID) }),
		"group.delete":    does(func(a *App, r Request) error { return a.deletePost(r.ID, r.Key) }),
		"group.read":      does(func(a *App, r Request) error { return a.readPosts(r.ID, r.List) }),
		"group.subscribe": does(func(a *App, r Request) error { return a.subscribe(r.ID, r.Yes) }),
		"group.share":     does(func(a *App, r Request) error { return a.giveGroup(r.ID, r.Folder, r.Kind) }),
		"group.sharemore": does(func(a *App, r Request) error { return a.giveNewMembers(r.ID) }),
		"group.notify":    does(func(a *App, r Request) error { return a.changeMine(r.ID, func(m *mine) { m.Notify = r.Yes }) }),
		// Key is the device; "" for this one.
		"group.space": does(func(a *App, r Request) error { return a.setPostSpace(r.Larger) }),
		"group.carry": does(func(a *App, r Request) error {
			d := a.Profile.ID
			if r.Key != "" {
				var err error
				if d, err = identity.ParseOnion(r.Key); err != nil {
					return err
				}
				if me, _ := a.group.Me(); !me.Has(d) {
					return errors.New("that is not one of your devices")
				}
			}
			return a.carry(d, r.ID, r.Yes, r.Days)
		}),
	} {
		groupRequests[name] = f
	}
}

var groupRequests = map[string]func(*App, Request) (any, error){}
