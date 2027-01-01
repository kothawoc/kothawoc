package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"personalsync/link"
	"personalsync/markdown"
	"personalsync/person"
	"personalsync/post"
)

// Conversations between two people. Each message is a signed post in a file that
// the user's own devices sync:
//
//	conversations/<person>/<time>-<hash>.eml
//	conversations/<person>/arrived/<hash>     it is on one of their devices
//	conversations/<person>/read.json
//
// Whichever own device has a link delivers what has not arrived. So it is enough
// if one device of either person is on when the other one comes.

const (
	talkService = "conversation@personalsync.v1"
	talkDir     = "conversations"
	readFile    = "read.json"
	// mostTalk is how much one person may leave here, in bytes and in messages.
	mostTalk     = 200 << 20
	mostMessages = 100_000
	shownTalk    = 300 // messages
	tooEarly     = 24 * time.Hour
	retryRefused = 10 * time.Minute
)

// TalkMessage is one of a conversation.
type TalkMessage struct {
	Key     string       `json:"key"`
	Mine    bool         `json:"mine"`
	Text    string       `json:"text"`
	Rich    string       `json:"rich,omitempty"` // with formatting for Qt, if there is any
	Time    time.Time    `json:"time"`
	Arrived bool         `json:"arrived"`           // of the user's own: on a device of the other one
	Answers string       `json:"answers,omitempty"` // the key of the message that this is an answer to
	Contact *ContactCard `json:"contact,omitempty"` // that was sent; Text says the same
	Files   []FileInfo   `json:"files"`
}

// readUpTo is until when the user has read a conversation.
type readUpTo struct {
	Until time.Time `json:"until"`
	ID    string    `json:"id"` // of the last message, as several can have one time
}

func (r readUpTo) before(p *post.Post) bool {
	return cmp.Or(p.Date.Compare(r.Until), cmp.Compare(p.ID, r.ID)) > 0
}

// talks is what the conversations hold, read again when something changed.
type talks struct {
	mu      sync.Mutex
	changed <-chan struct{}
	me      person.ID
	posts   map[string]*post.Post // by path; nil for what is not a post. A name never gets another content.
	all     map[person.ID]*talk
	noted   map[string]bool // posts, by path, that the user was told about, or that were there at the start
	started bool
	refused map[string]time.Time // by path, when a device last did not want it
}

type talk struct {
	list      []stored // in order, without what was deleted
	arrived   map[string]bool
	cancelled map[string]bool     // Message-IDs by their author, see cancelKey
	leftovers []string            // files to delete, because of a cancel
	unsent    []stored            // the user's own, with cancels
	follow    map[string][]stored // those that only bring files, by cancelKey of the message
	until     readUpTo
	theirs    int
	bytes     int64
}

type stored struct {
	*post.Post // without its files and Raw
	path       string
	size       int64
}

func cancelKey(who person.ID, id string) string { return who.String() + " " + id }

func talkFolder(id person.ID) string { return path.Join(talkDir, id.String()) }

func talkFile(id person.ID, p post.Post) string {
	return path.Join(talkFolder(id), fmt.Sprintf("%s-%s.eml", p.Date.Format("20060102T150405"), p.Hash()))
}

// talk returns a conversation, which must not be changed.
func (a *App) conversation(id person.ID) *talk {
	a.talk.mu.Lock()
	defer a.talk.mu.Unlock()
	a.readTalks()
	if t := a.talk.all[id]; t != nil {
		return t
	}
	return &talk{}
}

// readTalks parses only new files. a.talk.mu is held.
func (a *App) readTalks() {
	t := &a.talk
	if t.changed != nil {
		select {
		case <-t.changed:
		default:
			return
		}
	}
	t.changed = a.files.Changed() // before reading, so that nothing is missed
	me, _ := a.group.Person()
	if me != t.me {
		t.me, t.posts = me, nil // it decides which ones belong here
	}
	posts := map[string]*post.Post{}
	t.all = map[person.ID]*talk{}
	for _, r := range a.files.List(talkDir) {
		parts := strings.Split(r.Path, "/")
		if len(parts) < 3 {
			continue
		}
		id, err := person.Parse(parts[1])
		if err != nil {
			continue
		}
		c := t.all[id]
		if c == nil {
			c = &talk{arrived: map[string]bool{}, cancelled: map[string]bool{}}
			t.all[id] = c
		}
		switch {
		case len(parts) == 4 && parts[2] == "arrived":
			c.arrived[parts[3]] = true
		case parts[2] == readFile:
			if b, _, err := a.files.Read(r.Path); err == nil {
				json.Unmarshal(b, &c.until)
			}
		case len(parts) == 3 && path.Ext(r.Path) == ".eml":
			p, known := t.posts[r.Path]
			if !known {
				b, _, err := a.files.Read(r.Path)
				if err != nil {
					continue
				}
				// Files can come from programs too.
				if q, err := post.Parse(b); err == nil && talkFile(id, q) == r.Path && q.Group == post.Conversation(me, id) && (q.Author == me || q.Author == id) {
					p = new(q.Light())
				}
			}
			posts[r.Path] = p
			if p == nil {
				continue
			}
			if p.Author == id {
				c.theirs++
				c.bytes += r.Size
			}
			if x, ok := p.Cancels(); ok {
				c.cancelled[cancelKey(p.Author, x)] = true
			}
			c.list = append(c.list, stored{p, r.Path, r.Size})
		}
	}
	t.posts = posts
	for _, c := range t.all {
		slices.SortFunc(c.list, func(x, y stored) int {
			return cmp.Or(x.Date.Compare(y.Date), cmp.Compare(x.ID, y.ID), cmp.Compare(x.path, y.path))
		})
		seen := map[string]bool{}
		c.list = slices.DeleteFunc(c.list, func(p stored) bool {
			k := cancelKey(p.Author, p.ID)
			_, cancels := p.Cancels()
			if !cancels && c.cancelled[k] {
				c.leftovers = append(c.leftovers, p.path)
				return true
			}
			if p.Author == me && !c.arrived[p.Hash()] {
				c.unsent = append(c.unsent, p)
			}
			twice := seen[k] // an author can make two posts with one ID
			seen[k] = true
			if p.Follows() && p.Control == "" && !twice {
				if n := len(p.References); n > 0 {
					first := cancelKey(p.Author, p.References[n-1])
					if c.follow == nil {
						c.follow = map[string][]stored{}
					}
					c.follow[first] = append(c.follow[first], p)
				}
				return true
			}
			return p.Control != "" || twice
		})
	}
}

// talksChanged tells the user about new messages, sends own ones, and removes
// what was deleted.
func (a *App) talksChanged() {
	type news struct {
		id person.ID
		p  stored
		n  int
	}
	var tell []news
	var gone []person.ID
	var remove []string
	t := &a.talk
	t.mu.Lock()
	a.readTalks()
	first := !t.started
	t.started = true
	if t.noted == nil {
		t.noted, t.refused = map[string]bool{}, map[string]time.Time{}
	}
	pending := false
	for id, c := range t.all {
		remove = append(remove, c.leftovers...)
		pending = pending || len(c.unsent) > 0
		var last *stored
		unread, had := 0, false
		for i, p := range c.list {
			if p.Author != id {
				continue
			}
			if !c.until.before(p.Post) {
				had = had || t.noted[p.path]
				delete(t.noted, p.path)
				continue
			}
			unread++
			if !t.noted[p.path] {
				t.noted[p.path] = true
				last = &c.list[i]
			}
		}
		switch {
		case first:
		case last != nil:
			tell = append(tell, news{id, *last, unread})
		case unread == 0 && had:
			gone = append(gone, id)
		}
	}
	t.mu.Unlock()
	for _, p := range remove {
		if err := a.files.Remove(p, nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
			a.log.Warn("cannot delete a message", "err", err)
		}
	}
	if pending {
		for _, l := range a.node.Friends() {
			a.deliver(l)
		}
	}
	if a.o.Notify == nil {
		return
	}
	for _, id := range gone {
		a.o.Notify(Note{ID: "talk " + id.String(), Gone: true})
	}
	for _, n := range tell {
		if _, ok := a.contacts()[n.id]; !ok {
			continue // the user has deleted them
		}
		title := a.personName(n.id)
		if n.n > 1 {
			title = fmt.Sprintf("%s (%d)", title, n.n)
		}
		a.o.Notify(Note{
			ID: "talk " + n.id.String(), Quote: true, Title: title, Text: clean(brief(n.p.Post), 300, true),
			Reply: a.answers(a.personName(n.id), func(text string) error { return errors.Join(a.say(n.id, text, "", nil), a.haveRead(n.id)) }),
		})
	}
}

// deliver sends a friend's device what has not arrived at any of theirs.
func (a *App) deliver(l *link.Link) {
	// Text does not wait for a video.
	a.soon("talk "+l.Peer.Onion(), func() { a.deliverThose(l, false) })
	a.soon("talk large "+l.Peer.Onion(), func() { a.deliverThose(l, true) })
}

func (a *App) deliverThose(l *link.Link, large bool) {
	id, ok := a.friendOf(l.Peer)
	if !ok {
		return
	}
	for _, p := range a.conversation(id).unsent {
		if p.size > smallMessage != large {
			continue
		}
		a.talk.mu.Lock()
		wait := time.Since(a.talk.refused[p.path]) < retryRefused
		a.talk.mu.Unlock()
		if wait || a.arrived(id, p) {
			continue
		}
		raw, _, err := a.files.Read(p.path)
		if err != nil {
			continue // deleted just now
		}
		err = a.handOver(l, raw)
		if errors.Is(err, errAway) {
			return // it waits for the next link
		}
		if err != nil {
			a.log.Info("a friend did not take a message", "err", err)
			a.talk.mu.Lock()
			a.talk.refused[p.path] = time.Now()
			a.talk.mu.Unlock()
			continue
		}
		// Several own devices may find out, and then have the same file.
		if _, err := a.files.Import(path.Join(talkFolder(id), "arrived", p.Hash()), []byte("ok\n"), p.Date); err != nil {
			a.log.Warn("cannot note that a message arrived", "err", err)
			return
		}
	}
}

func (a *App) arrived(id person.ID, p stored) bool {
	_, ok := a.files.Stat(path.Join(talkFolder(id), "arrived", p.Hash()))
	return ok
}

func (a *App) handOver(l *link.Link, raw []byte) error {
	ch, err := l.Open(talkService, nil)
	if err != nil {
		if errors.Is(err, link.ErrRefused) {
			return err
		}
		return errAway
	}
	defer ch.Close()
	slow := beingPatient(ch)
	defer slow.t.Stop()
	if _, err := slow.Write(raw); err != nil {
		return errAway
	}
	ch.CloseWrite()
	switch s, err := readAll(ch, 500); {
	case s == "ok":
		return nil
	case err != nil || s == "":
		return errAway // the link broke, so nobody knows whether it arrived
	default:
		return errorOf(clean(s, 200, false))
	}
}

func (a *App) receiveTalk(l *link.Link, ch link.Channel, _ []byte) {
	slow := beingPatient(ch)
	defer slow.t.Stop()
	raw, err := readAll(slow, post.Most)
	if err == nil {
		err = a.takeMessage(l, []byte(raw))
	}
	if err != nil {
		a.log.Info("message of a friend not taken", "err", err)
		fmt.Fprint(ch, clean(err.Error(), 200, false))
		return
	}
	fmt.Fprint(ch, "ok")
}

// takeMessage keeps a message that a friend's device brought. It may have been
// written on another device of theirs, even one that is gone by now: this one
// vouches for it.
func (a *App) takeMessage(l *link.Link, raw []byte) error {
	who, ok := a.friendOf(l.Peer)
	if !ok {
		return errors.New("not allowed")
	}
	me, ok := a.group.Person()
	if !ok {
		return errNoCard
	}
	p, err := post.Parse(raw)
	if err != nil {
		return err
	}
	switch {
	case p.Author != who:
		return errors.New("that message is by somebody else")
	case p.Group != post.Conversation(me, who):
		return errors.New("that message is for another conversation")
	case p.Date.After(time.Now().Add(tooEarly)):
		return errors.New("the message is from the future. Is the clock of that device right?")
	}
	c := a.conversation(who)
	if c.theirs >= mostMessages || c.bytes+int64(len(raw)) > mostTalk {
		return errors.New("the conversation is full")
	}
	if c.cancelled[cancelKey(who, p.ID)] {
		return nil // it was deleted before it came
	}
	_, err = a.files.Import(talkFile(who, p), raw, p.Date)
	return err
}

// write makes a post in a conversation and has it delivered.
func (a *App) writeTalk(id person.ID, p post.Post) (post.Post, error) {
	me, ok := a.group.Me()
	if !ok || !a.group.Certified() {
		return p, errNoCard
	}
	if _, ok := a.trustedPerson(id); !ok {
		return p, errors.New("tick \"Connect directly\" for that person first")
	}
	p.Group, p.Name = post.Conversation(me.ID, id), a.contacts()[me.ID].name
	p.Subject = cmp.Or(p.Subject, "Conversation")
	q, err := post.New(p, a.Profile.Key, me.Statements[a.Profile.ID])
	if err != nil {
		return q, err
	}
	if _, err := a.files.Import(talkFile(id, q), q.Raw, q.Date); err != nil {
		return q, err
	}
	a.changed()
	return q, nil
}

func (a *App) find(id person.ID, key string) (stored, error) {
	for _, p := range a.conversation(id).list {
		if p.Hash() == key {
			return p, nil
		}
	}
	return stored{}, errors.New("that message is gone")
}

func (a *App) say(id person.ID, text, answers string, files []post.File) error {
	_, err := a.sayTo(id, text, answers, files)
	return err
}

func (a *App) sayTo(id person.ID, text, answers string, files []post.File) (key string, err error) {
	p := post.Post{Text: text, Files: files}
	if answers != "" {
		to, err := a.find(id, answers)
		if err != nil {
			return "", err
		}
		p.References = append(slices.Clone(to.References), to.ID)
	}
	first, more, err := post.Spread(p, post.Most)
	if err != nil {
		return "", err
	}
	q, err := a.writeTalk(id, first)
	for _, x := range more {
		if err != nil {
			return "", err
		}
		x.References = append(slices.Clone(q.References), q.ID)
		_, err = a.writeTalk(id, x)
	}
	return q.Hash(), err
}

// unsay deletes one of the user's own messages, on both sides.
func (a *App) unsay(id person.ID, key string) error {
	p, err := a.find(id, key)
	if err != nil {
		return err
	}
	if me, _ := a.group.Person(); p.Author != me {
		return errors.New("only who wrote a message can delete it")
	}
	for _, x := range append(slices.Clone(a.conversation(id).follow[cancelKey(p.Author, p.ID)]), p) {
		if _, err := a.writeTalk(id, post.Post{Control: "cancel <" + x.ID + ">", Subject: "cmsg cancel <" + x.ID + ">"}); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) haveRead(id person.ID) error {
	c := a.conversation(id)
	until := c.until
	for _, p := range c.list {
		if p.Author == id && until.before(p.Post) {
			until = readUpTo{p.Date, p.ID}
		}
	}
	if until == c.until {
		return nil
	}
	b, err := json.Marshal(until)
	if err != nil {
		return err
	}
	_, err = a.files.Write(path.Join(talkFolder(id), readFile), b, nil)
	return err
}

func (c *talk) message(p stored, id person.ID) TalkMessage {
	rich, _ := markdown.Render(p.Text)
	arrived := c.arrived[p.Hash()]
	for _, x := range c.follow[cancelKey(p.Author, p.ID)] {
		arrived = arrived && c.arrived[x.Hash()]
	}
	return TalkMessage{Key: p.Hash(), Mine: p.Author != id, Text: p.Text, Rich: rich, Time: p.Date, Arrived: arrived}
}

// messages are the newest ones, in order.
func (a *App) messages(id person.ID) []TalkMessage {
	c := a.conversation(id)
	keys := map[string]string{}
	out := []TalkMessage{}
	for i, p := range c.list {
		keys[p.ID] = p.Hash()
		if i < len(c.list)-shownTalk {
			continue
		}
		m := c.message(p, id)
		m.Contact, m.Files = a.cardIn(p), infos(a.filesIn(id, c, p))
		if n := len(p.References); n > 0 {
			m.Answers = keys[p.References[n-1]]
		}
		out = append(out, m)
	}
	return out
}

func (a *App) talkState(id person.ID) (unread int, last *TalkMessage) {
	c := a.conversation(id)
	for _, p := range c.list {
		if p.Author == id && c.until.before(p.Post) {
			unread++
		}
	}
	if n := len(c.list); n > 0 {
		m := c.message(c.list[n-1], id)
		m.Text, m.Rich = clean(brief(c.list[n-1].Post), 100, false), ""
		last = &m
	}
	return unread, last
}
