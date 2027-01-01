package app

import (
	"cmp"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"path"
	"slices"
	"strings"

	"personalsync/chat"
	"personalsync/localtls"
	"personalsync/markdown"
	"personalsync/matrix"
	"personalsync/news"
	"personalsync/person"
	"personalsync/post"
	"personalsync/xmpp"
)

// chats shows conversations and groups to programs that speak other protocols.
type chats struct{ a *App }

const (
	withFriend = "p-" // and the person's ID
	inGroup    = "g-" // and the name of the group
	mostShown  = 200  // people in a group that programs are told of
	matrixFile = "matrix.json"
)

// marks keeps a text from being taken for Markdown.
var marks = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "`", "\\`", "[", `\[`, "<", `\<`, "~", `\~`, "&", `\&`)

var errNoRoom = errors.New("there is no such room")

func (a *App) serveMatrix(p *part, ln net.Listener) error {
	s := &matrix.Server{Stream: chat.NewStream(chats{a}), Log: a.log, Keep: func(m map[string]*matrix.Kept) error {
		b, err := json.Marshal(m)
		if err != nil {
			return err
		}
		return a.Profile.WriteSecret(matrixFile, b)
	}}
	b, err := a.Profile.ReadSecret(matrixFile)
	if err == nil {
		err = json.Unmarshal(b, &s.Kept)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		a.log.Warn("Matrix programs may have to log in again", "err", err)
	}
	return s.Serve(ln, a.pass, p.ctx.Done())
}

func (a *App) serveXMPP(p *part, ln net.Listener) error {
	s := &xmpp.Server{Stream: chat.NewStream(chats{a}), Log: a.log}
	if a.on("tls") {
		cert, err := localtls.Load(a.Profile.Dir, a.Profile)
		if err != nil {
			return err
		}
		s.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	}
	return s.Serve(ln, a.pass, p.ctx.Done())
}

func (c chats) Changed() []<-chan struct{} {
	return []<-chan struct{}{c.a.files.Changed(), c.a.news.Changed()}
}

func (c chats) Me() (chat.Person, bool) {
	me, ok := c.a.group.Person()
	return c.person(me), ok
}

func (c chats) person(id person.ID) chat.Person {
	return chat.Person{ID: id.String(), Name: cmp.Or(c.a.contacts()[id].name, id.String()[:8])}
}

// room finds out what a name stands for.
func (c chats) room(room string) (friend person.ID, group string, err error) {
	if s, ok := strings.CutPrefix(room, withFriend); ok {
		friend, err = person.Parse(s)
		if _, known := c.a.contacts()[friend]; err == nil && !known {
			err = errNoRoom
		}
		return friend, "", err
	}
	if s, ok := strings.CutPrefix(room, inGroup); ok && c.a.mineOf(s).Subscribed {
		if g, here := c.a.news.Group(s); here && g.Known && !g.Removed {
			return friend, s, nil
		}
	}
	return friend, "", errNoRoom
}

func (c chats) Rooms() []chat.Room {
	a := c.a
	me, ok := a.group.Person()
	if !ok {
		return nil
	}
	var out []chat.Room
	for id, x := range a.contacts() {
		who, trusted := a.trustedPerson(id)
		t := a.conversation(id)
		if id == me || a.ignores(id) || !trusted && len(t.list) == 0 {
			continue
		}
		r := chat.Room{ID: withFriend + id.String(), Name: cmp.Or(x.name, id.String()[:8]), Direct: true, People: []chat.Person{c.person(id)}, MayWrite: trusted && a.group.Certified(), Online: len(a.friendLinks(who)) > 0}
		for _, p := range t.list {
			if p.Author == id && t.until.before(p.Post) {
				r.Unread++
			} else if r.Unread == 0 {
				r.Read = p.Hash()
			}
		}
		out = append(out, r)
	}
	for _, g := range a.news.Groups() {
		m := a.mineOf(g.Name)
		if !m.Subscribed || !g.Known || g.Removed {
			continue
		}
		yes, _ := g.MayPost(me)
		r := chat.Room{
			ID: inGroup + g.Name, Name: cmp.Or(clean(g.Settings.Title, 100, false), g.Name), About: clean(g.Settings.Description, 1000, true),
			MayWrite: yes && a.group.Certified(), Owner: g.Owner == me,
		}
		there := map[person.ID]bool{me: true}
		add := func(id person.ID, said string) {
			if !there[id] && len(there) < mostShown && !a.ignores(id) {
				there[id] = true
				r.People = append(r.People, chat.Person{ID: id.String(), Name: a.authorName(id, said)})
			}
		}
		// Who wrote something comes first, as programs want to know who that is.
		for _, e := range slices.Backward(c.entries(g.Name)) {
			if add(e.Author, e.Name); e.Author != me && !m.hasRead(e) {
				r.Unread++
				r.Read = ""
			} else if r.Read == "" {
				r.Read = e.Key
			}
		}
		for _, id := range append([]person.ID{g.Owner}, g.Settings.Members...) {
			add(id, "")
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(x, y chat.Room) int { return cmp.Compare(x.ID, y.ID) })
	return out
}

// entries are the posts of a group to show, in order.
func (c chats) entries(group string) []*news.Entry {
	l := slices.DeleteFunc(slices.Clone(c.a.news.Entries(group)), func(e *news.Entry) bool { return e.Follows || c.a.ignores(e.Author) })
	slices.SortStableFunc(l, func(x, y *news.Entry) int { return cmp.Or(x.Date.Compare(y.Date), cmp.Compare(x.ID, y.ID)) })
	return l
}

func (c chats) List(room string) []chat.Item {
	friend, group, err := c.room(room)
	if err != nil {
		return nil
	}
	var out []chat.Item
	if group == "" {
		t := c.a.conversation(friend)
		for _, p := range t.list {
			out = append(out, chat.Item{Key: p.Hash(), Posts: len(t.follow[cancelKey(p.Author, p.ID)])})
		}
		return out
	}
	more := map[string]int{}
	for _, e := range c.a.news.Entries(group) {
		if n := len(e.Refs); e.Follows && n > 0 {
			more[cancelKey(e.Author, e.Refs[n-1])]++
		}
	}
	for _, e := range c.entries(group) {
		out = append(out, chat.Item{Key: e.Key, Posts: more[cancelKey(e.Author, e.ID)]})
	}
	return out
}

func (c chats) Message(room, key string) (m chat.Message, ok bool) {
	a := c.a
	friend, group, err := c.room(room)
	if err != nil {
		return m, false
	}
	me, _ := a.group.Person()
	var files []attached
	if group == "" {
		p, err := a.find(friend, key)
		if err != nil {
			return m, false
		}
		t := a.conversation(friend)
		m = chat.Message{Author: c.person(p.Author), Mine: p.Author == me, Text: p.Text, Time: p.Date}
		if n := len(p.References); n > 0 {
			for _, x := range t.list {
				if x.ID == p.References[n-1] {
					m.Answers = x.Hash()
				}
			}
		}
		files = a.filesIn(friend, t, p)
	} else {
		e, here := a.news.Get(key)
		if !here || e.Group != group || e.Follows || a.ignores(e.Author) {
			return m, false
		}
		m = chat.Message{Author: chat.Person{ID: e.Author.String(), Name: a.authorName(e.Author, e.Name)}, Mine: e.Author == me, Text: a.lightPost(key).Text, Time: e.Date}
		for _, id := range slices.Backward(e.Refs) {
			if l := a.news.Find(group, id); len(l) > 0 {
				m.Answers = l[0].Key
				break
			}
		}
		// A chat has no subjects, so that of a new thread goes on top, unless the text says it.
		if first, _, _ := strings.Cut(strings.TrimSpace(markdown.Plain(m.Text)), "\n"); len(e.Refs) == 0 && e.Subject != "" && !strings.HasPrefix(first, strings.TrimSuffix(e.Subject, "…")) {
			m.Text = strings.TrimSpace("**" + marks.Replace(e.Subject) + "**\n\n" + m.Text)
		}
		files = a.filesOf(e, a.followers(e))
	}
	m.Key = key
	m.HTML, _ = markdown.Render(m.Text)
	m.Plain = cmp.Or(strings.TrimSpace(markdown.Text(m.Text)), m.Text)
	for _, f := range files {
		if f.Have < f.Parts {
			break // the later ones wait for it, so that the order never changes
		}
		m.Files = append(m.Files, chat.File{Ref: f.Ref, Name: f.Name, Kind: f.kind, Size: f.Size, Picture: f.Look == "picture"})
	}
	return m, true
}

func (c chats) Say(room, text, answers string, files []post.File) (string, error) {
	friend, group, err := c.room(room)
	if err != nil {
		return "", err
	}
	for i, f := range files {
		if len(f.Data) == 0 {
			return "", errors.New("that file is empty")
		}
		files[i] = attachment(post.FileName(f.Name), f.Data)
	}
	if strings.TrimSpace(text) == "" && len(files) == 0 {
		return "", errors.New("write something first")
	}
	if group != "" {
		return c.a.write(group, "", text, answers, files)
	}
	return c.a.sayTo(friend, text, answers, files)
}

func (c chats) Unsay(room, key string) error {
	friend, group, err := c.room(room)
	if err != nil {
		return err
	}
	if group != "" {
		return c.a.deletePost(group, key)
	}
	return c.a.unsay(friend, key)
}

func (c chats) ReadUpTo(room, key string) error {
	friend, group, err := c.room(room)
	if err != nil {
		return err
	}
	if group == "" {
		p, err := c.a.find(friend, key)
		if err != nil {
			return err
		}
		if t := c.a.conversation(friend); !t.until.before(p.Post) {
			return nil
		}
		b, err := json.Marshal(readUpTo{p.Date, p.ID})
		if err != nil {
			return err
		}
		_, err = c.a.files.Write(path.Join(talkFolder(friend), readFile), b, nil)
		return err
	}
	var keys []string
	m := c.a.mineOf(group)
	l := c.entries(group)
	i := slices.IndexFunc(l, func(e *news.Entry) bool { return e.Key == key })
	for _, e := range l[:i+1] {
		if !m.hasRead(e) {
			keys = append(keys, e.Key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	defer c.a.changed()
	return c.a.readPosts(group, keys)
}

func (c chats) File(ref string, w io.Writer) error {
	f, err := c.a.attachment(ref)
	if err != nil {
		return err
	}
	return f.write(w)
}

func (c chats) Look(ref string) ([]byte, error) { return c.a.lookAt(ref) }
