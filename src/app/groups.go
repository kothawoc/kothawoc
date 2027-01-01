package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/link"
	"personalsync/news"
	"personalsync/person"
	"personalsync/post"
	"personalsync/profile"
)

// Groups. The posts are in package news. What the user has chosen is in the
// synced files:
//
//	groups/carried/<device>.json   which groups that device has
//	groups/of/<group>.json         subscribed, and what was read

const (
	postsService  = "posts@personalsync.v1"        // for passing on
	groupsService = "groups@personalsync.v1"       // which there are
	newestService = "newest-posts@personalsync.v1" // to look into one without carrying it

	groupsDir    = "groups"
	mostPosts    = 1000 // MB, of all groups on this device, unless the user chooses
	leastPosts   = 10
	groupsFile   = "groups.json" // in the profile
	mostListed   = 500           // groups
	mostNewest   = 100           // posts
	newestBytes  = 4 << 20
	mostReadKeys = 500
)

// carried is what one device has.
type carried struct {
	Groups map[string]news.Keep `json:"groups"`
}

// mine is what the user has decided about a group.
type mine struct {
	Subscribed bool `json:"subscribed"`
	Notify     bool `json:"notify"` // of each new post
	// Read are the posts, by key, that were read after Before.
	Before time.Time `json:"before"`
	Read   []string  `json:"read"`
}

func (m mine) hasRead(e *news.Entry) bool {
	return !e.Date.After(m.Before) || slices.Contains(m.Read, e.Key)
}

// found is a group that a linked device has.
type found struct {
	news.Group
	control []byte
	at      map[identity.ID]bool
}

// GroupInfo is a group as the user sees it.
type GroupInfo struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Owner       string            `json:"owner"`
	OwnerName   string            `json:"ownerName"`
	Mine        bool              `json:"mine"`
	Kind        string            `json:"kind"`
	Posting     string            `json:"posting"`
	Days        int               `json:"days"` // -1 for good
	Most        int               `json:"most"` // bytes in a post
	Members     []string          `json:"members"`
	Posters     []string          `json:"posters"`
	Subscribed  bool              `json:"subscribed"`
	Notify      bool              `json:"notify"`
	Here        bool              `json:"here"` // on this device
	Known       bool              `json:"known"`
	Removed     bool              `json:"removed"`
	MayPost     bool              `json:"mayPost"`
	OnlyAnswer  bool              `json:"onlyAnswer"`
	Unread      int               `json:"unread"`
	Gives       map[string]string `json:"gives"`   // calendars and address books, with how the members have them
	Without     []string          `json:"without"` // names of members who do not get those yet
	Alone       bool              `json:"alone"`   // private, and no other member is a friend
	Devices     []GroupDevice     `json:"devices"` // the user's own
	At          []string          `json:"at"`      // names of others that have it, when browsing
}

// GroupDevice says whether an own device has a group.
type GroupDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Has  bool   `json:"has"`
	Days int    `json:"days"` // 0 as the owner says
}

// GroupSpace is what the groups take on this device, in MB, and what they may.
type GroupSpace struct {
	Used int64 `json:"used"`
	Most int64 `json:"most"`
}

type groupChoice struct {
	Most int64 `json:"most"`
}

func (a *App) loadPostSpace() error {
	x := groupChoice{}
	if err := a.Profile.Load(groupsFile, &x); err != nil {
		return err
	}
	if x.Most < leastPosts {
		x.Most = mostPosts
	}
	a.postSpace.Store(x.Most)
	return nil
}

// setPostSpace changes that. If it is less than before, the oldest posts are
// deleted here at once.
func (a *App) setPostSpace(mb int64) error {
	if mb < leastPosts || mb > 1e6 {
		return fmt.Errorf("choose between %d MB and 1000000 MB", leastPosts)
	}
	if err := a.Profile.Save(groupsFile, groupChoice{mb}); err != nil {
		return err
	}
	a.postSpace.Store(mb)
	return a.news.Expire()
}

func (a *App) startNews(st profile.Storage) error {
	if err := a.loadPostSpace(); err != nil {
		return err
	}
	dir := filepath.Join(a.Profile.Dir, st.Groups)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	d, err := st.IndexDisk(dir)
	if err != nil {
		return err
	}
	a.closer = append(a.closer, func() { d.Close() })
	index, err := disk.Plain(dir)
	if err != nil {
		return err
	}
	a.closer = append(a.closer, func() { index.Close() })
	lines, err := st.Lines()
	if err != nil {
		return err
	}
	a.news, err = news.Open(d, news.Options{
		Index: index, Lines: lines, Log: a.log, Limit: func() int64 { return a.postSpace.Load() * 1e6 },
		Gone: func(id person.ID) (out []person.Statement) {
			for _, s := range a.persons.Get(id).Statements {
				if s.Removed {
					out = append(out, s)
				}
			}
			return out
		},
	})
	if err != nil {
		return err
	}
	a.closer = append(a.closer, func() { a.news.Close() })
	a.passer = &news.Passer{Self: a.Profile.ID, Store: a.news, Log: a.log, May: a.newsPeer}
	serve := func(l *link.Link, ch link.Channel, _ []byte) {
		if err := a.passer.Serve(l.Peer, ch); err != nil && !errors.Is(err, io.EOF) {
			a.log.Debug("stopped offering posts", "err", err)
		}
	}
	for _, s := range []map[string]link.Handler{a.node.Services, a.node.FriendServices} {
		s[postsService], s[groupsService], s[newestService] = serve, a.sendGroups, a.sendNewest
	}
	os.RemoveAll(a.playDir()) // left from when the computer was stopped
	a.closer = append(a.closer, func() { os.RemoveAll(a.playDir()) })
	a.carryGroups()
	_, a.seenNews = a.news.After(0) // what is there already is no news
	a.wg.Go(a.watchNews)
	a.wg.Go(a.watchShared)
	return nil
}

func (a *App) newsPeer(d identity.ID) (news.Peer, bool) {
	if a.Profile.Trusted(d) {
		me, _ := a.group.Person()
		return news.Peer{Device: d, Person: me, Own: true}, true
	}
	who, ok := a.friendOf(d)
	return news.Peer{Device: d, Person: who}, ok
}

// pullNews takes posts from a device for as long as there is a link.
func (a *App) pullNews(peer identity.ID) {
	a.soon("news "+peer.Onion(), func() {
		wait := time.Second
		for a.ctx.Err() == nil {
			ch, err := a.node.Open(peer, postsService, nil)
			if errors.Is(err, link.ErrNotLinked) || errors.Is(err, link.ErrRefused) {
				return // the next link starts this again
			}
			if err == nil {
				began := time.Now()
				if err = a.passer.Pull(a.ctx, peer, ch); err == nil {
					wait = time.Second
					continue
				}
				if time.Since(began) > time.Minute { // it went well for some time
					wait = time.Second
				}
				a.log.Debug("stopped taking posts", "err", err)
			}
			if !sleep(a.ctx, wait) {
				return
			}
			wait = min(2*wait, time.Minute)
		}
	})
}

func (a *App) watchNews() {
	hourly := time.NewTicker(time.Hour)
	defer hourly.Stop()
	for {
		c := a.news.Changed() // before looking, so that nothing is missed
		a.renewSettings()
		a.followMembers()
		a.tellNews()
		a.changed()
		select {
		case <-a.ctx.Done():
			return
		case <-c:
			sleep(a.ctx, 100*time.Millisecond) // more often follows
		case <-hourly.C:
			if err := a.news.Expire(); err != nil {
				a.log.Warn("cannot delete old posts", "err", err)
			}
		}
	}
}

func carriedFile(d identity.ID) string {
	return path.Join(groupsDir, "carried", news.Short(d)+".json")
}

func mineFile(group string) string { return path.Join(groupsDir, "of", group+".json") }

func (a *App) readJSON(name string, to any) {
	if b, _, err := a.files.Read(name); err == nil {
		if err := json.Unmarshal(b, to); err != nil {
			a.log.Warn("cannot read", "file", name, "err", err)
		}
	}
}

func (a *App) writeJSON(name string, from any) error {
	b, err := json.MarshalIndent(from, "", " ")
	if err == nil {
		_, err = a.files.Write(name, b, nil)
	}
	return err
}

func (a *App) carriedBy(d identity.ID) carried {
	var c carried
	a.readJSON(carriedFile(d), &c)
	if c.Groups == nil {
		c.Groups = map[string]news.Keep{}
	}
	return c
}

func (a *App) mineOf(group string) (m mine) {
	a.readJSON(mineFile(group), &m)
	return m
}

func (a *App) changeMine(group string, f func(*mine)) error {
	a.newsMu.Lock()
	defer a.newsMu.Unlock()
	m := a.mineOf(group)
	f(&m)
	return a.writeJSON(mineFile(group), m)
}

// carryGroups does what the synced files say, which may have changed on another device.
func (a *App) carryGroups() {
	if err := a.news.SetCarried(a.carriedBy(a.Profile.ID).Groups); err != nil {
		a.log.Warn("cannot change which groups are here", "err", err)
	}
	a.news.Kick() // people may have changed too
}

func (a *App) carry(d identity.ID, group string, yes bool, days int) error {
	if _, ok := news.OwnerOf(group); !ok {
		return errors.New("that is not a group")
	}
	if days < news.Forever {
		return errors.New("impossible number of days")
	}
	a.newsMu.Lock()
	c := a.carriedBy(d)
	if yes {
		c.Groups[group] = news.Keep{Days: days}
	} else {
		delete(c.Groups, group)
	}
	err := a.writeJSON(carriedFile(d), c)
	a.newsMu.Unlock()
	if err != nil || d != a.Profile.ID {
		return err
	}
	a.carryGroups()
	a.mu.Lock()
	f := a.found[group]
	a.mu.Unlock()
	if g, _ := a.news.Group(group); yes && f != nil && !g.Known {
		for from := range f.at {
			if p, ok := a.newsPeer(from); ok {
				if _, err := a.news.Accept(news.WithPath([]string{news.Short(from)}, f.control), p); err == nil {
					break
				}
			}
		}
	}
	return nil
}

func (a *App) subscribe(group string, yes bool) error {
	if yes {
		if g, here := a.news.Group(group); !here || !g.Known {
			a.mu.Lock()
			seen := a.found[group] != nil
			a.mu.Unlock()
			if owner, ok := news.OwnerOf(group); ok && !seen {
				// Friends are only asked for groups with known settings.
				if me, has := a.group.Person(); !has || owner != me {
					a.browse()
				}
			}
			if err := a.carry(a.Profile.ID, group, true, 0); err != nil {
				return err
			}
		}
	}
	if !yes {
		if err := a.endGroupShares(group); err != nil {
			return err
		}
	}
	return a.changeMine(group, func(m *mine) { m.Subscribed = yes })
}

// sendGroups lists the groups that a device may know about.
func (a *App) sendGroups(l *link.Link, ch link.Channel, _ []byte) {
	p, ok := a.newsPeer(l.Peer)
	if !ok {
		return
	}
	out := json.NewEncoder(ch)
	n := 0
	for _, g := range a.news.Groups() {
		if key, ok := a.news.Control(g.Name); ok && !g.Removed && (p.Own || g.Member(p.Person)) && n < mostListed {
			if x, err := a.news.Post(key); err == nil && out.Encode(x.Raw) != nil {
				return
			}
			n++
		}
	}
}

// browse asks linked devices which groups they have.
func (a *App) browse() []GroupInfo {
	links := map[identity.ID]*link.Link{}
	for _, l := range append(a.node.Links(), a.node.Friends()...) {
		links[l.Peer] = l
	}
	type answer struct {
		from identity.ID
		list [][]byte
	}
	answers := make(chan answer)
	for d, l := range links {
		go func() {
			x := answer{from: d}
			defer func() { answers <- x }()
			ch, err := l.Open(groupsService, nil)
			if err != nil {
				return
			}
			defer ch.Close()
			defer time.AfterFunc(20*time.Second, func() { ch.Close() }).Stop()
			in := json.NewDecoder(io.LimitReader(ch, 50<<20))
			for range mostListed {
				var raw []byte
				if in.Decode(&raw) != nil {
					return
				}
				x.list = append(x.list, raw)
			}
		}()
	}
	all := map[string]*found{}
	me, _ := a.group.Person()
	for range links {
		x := <-answers
		for _, raw := range x.list {
			g, _, err := news.Describe(raw)
			if err != nil || !g.Member(me) {
				continue
			}
			f := all[g.Name]
			if f == nil {
				f = &found{at: map[identity.ID]bool{}}
				all[g.Name] = f
			}
			if g.Changed.After(f.Changed) {
				f.Group, f.control = g, raw
			}
			f.at[x.from] = true
		}
	}
	a.mu.Lock()
	a.found = all
	a.mu.Unlock()
	out := []GroupInfo{}
	for _, f := range all {
		i := a.groupInfo(f.Group)
		for d := range f.at {
			if a.Profile.Trusted(d) {
				i.At = append(i.At, DeviceName(a.Profile, d))
			} else if who, ok := a.friendOf(d); ok && !slices.Contains(i.At, a.personName(who)) {
				i.At = append(i.At, a.personName(who))
			}
		}
		slices.Sort(i.At)
		out = append(out, i)
	}
	sortGroups(out)
	return out
}

func sortGroups(l []GroupInfo) {
	slices.SortFunc(l, func(x, y GroupInfo) int {
		return cmp.Or(cmp.Compare(strings.ToLower(x.Title), strings.ToLower(y.Title)), cmp.Compare(x.ID, y.ID))
	})
}

func idsOf(l []person.ID) []string {
	out := []string{}
	for _, id := range l {
		out = append(out, id.String())
	}
	return out
}

func (a *App) groupInfo(g news.Group) GroupInfo {
	me, _ := a.group.Person()
	m := a.mineOf(g.Name)
	_, here := a.news.Group(g.Name)
	short := g.Name[strings.Index(g.Name, ".")+1:]
	i := GroupInfo{
		ID: g.Name, Title: cmp.Or(clean(g.Settings.Title, 100, false), short), Description: clean(g.Settings.Description, 2000, true),
		Owner: g.Owner.String(), OwnerName: a.authorName(g.Owner, ""), Mine: g.Owner == me, Kind: g.Settings.Kind, Posting: g.Settings.Posting, Days: g.Settings.Days,
		Members: idsOf(g.Settings.Members), Posters: idsOf(g.Settings.Posters), Subscribed: m.Subscribed, Notify: m.Notify,
		Here: here, Known: g.Known, Removed: g.Removed, Devices: []GroupDevice{}, At: []string{},
	}
	i.MayPost, i.OnlyAnswer = g.MayPost(me)
	i.Gives, i.Without = a.groupGives(g)
	i.MayPost = i.MayPost && here
	own, _ := a.group.Me()
	for _, d := range own.Devices() {
		k, has := a.carriedBy(d).Groups[g.Name]
		x := GroupDevice{ID: d.Onion(), Name: DeviceName(a.Profile, d), Has: has, Days: k.Days}
		if d == a.Profile.ID {
			x.Name = a.Profile.Name()
		}
		i.Devices = append(i.Devices, x)
	}
	if g.Known && g.Settings.Kind == news.Private {
		i.Alone = true
		for _, id := range append([]person.ID{g.Owner}, g.Settings.Members...) {
			if _, ok := a.trustedPerson(id); ok && id != me {
				i.Alone = false
			}
		}
	}
	for _, e := range a.news.Entries(g.Name) {
		if e.Author != me && !e.Follows && !m.hasRead(e) && !a.persons.Get(e.Author).Link.Ignored {
			i.Unread++
		}
	}
	return i
}

func (a *App) groupList() []GroupInfo {
	out := []GroupInfo{}
	have := map[string]bool{}
	for _, g := range a.news.Groups() {
		have[g.Name] = true
		out = append(out, a.groupInfo(g))
	}
	for _, r := range a.files.List(path.Join(groupsDir, "of")) { // on other devices only
		name := strings.TrimSuffix(path.Base(r.Path), ".json")
		if owner, ok := news.OwnerOf(name); ok && !have[name] && a.mineOf(name).Subscribed {
			g := news.Group{Name: name, Owner: owner}
			a.mu.Lock()
			if f := a.found[name]; f != nil {
				g = f.Group
			}
			a.mu.Unlock()
			out = append(out, a.groupInfo(g))
		}
	}
	sortGroups(out)
	return out
}

// shortName makes a name such as "holidays-2027" from a title.
func shortName(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range norm.NFKD.String(strings.ToLower(title)) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		case !unicode.Is(unicode.Mn, r):
			dash = true
		}
		if b.Len() >= 30 {
			break
		}
	}
	return strings.Trim(cmp.Or(b.String(), "group"), "-")
}

func persons(l []string) (out []person.ID, err error) {
	for _, s := range l {
		id, err := person.Parse(s)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// govern sends the settings of an own group, or that it is gone.
func (a *App) govern(what, name string, s news.Settings) error {
	text, err := s.Text()
	if err != nil {
		return err
	}
	_, err = a.publish(post.Post{Group: name, Control: what + " " + name, Subject: "cmsg " + what + " " + name, Text: text})
	return err
}

// publish signs a post and puts it where others get it from.
func (a *App) publish(p post.Post) (string, error) {
	me, ok := a.group.Me()
	if !ok || !a.group.Certified() {
		return "", errNoCard
	}
	p.Name = a.contacts()[me.ID].name
	q, err := post.New(p, a.Profile.Key, me.Statements[a.Profile.ID])
	if err != nil {
		return "", err
	}
	return a.news.Add(q)
}

func (a *App) createGroup(r Request) (string, error) {
	me, ok := a.group.Person()
	if !ok || !a.group.Certified() {
		return "", errNoCard
	}
	members, err := persons(r.List)
	if err != nil {
		return "", err
	}
	s := news.Settings{Kind: r.Kind, Title: r.Name, Description: r.Text, Posting: r.Posting, Days: r.Days, Most: int(r.Larger), Members: members}
	if _, err := s.Text(); err != nil {
		return "", err
	}
	short := shortName(r.Name)
	for n := 1; ; n++ {
		x := short
		if n > 1 {
			x = fmt.Sprintf("%s-%d", short, n)
		}
		name, err := news.Name(me, x)
		if err != nil {
			return "", err
		}
		if a.taken(name) {
			continue
		}
		if err := a.subscribe(name, true); err != nil {
			return "", err
		}
		if err := a.govern("newgroup", name, s); err != nil {
			a.subscribe(name, false)
			a.carry(a.Profile.ID, name, false, 0)
			return "", err
		}
		return name, nil
	}
}

// taken says whether a name was ever used, on any own device.
func (a *App) taken(name string) bool {
	if a.files.Known(mineFile(name)) {
		return true
	}
	_, ok := a.news.Group(name)
	return ok
}

func (a *App) ownGroup(name string) (news.Group, error) {
	g, ok := a.news.Group(name)
	me, has := a.group.Person()
	switch {
	case !ok || !g.Known:
		return g, errors.New("do that on a device that has the group")
	case !has || g.Owner != me:
		return g, errors.New("only the owner of a group can do that")
	}
	return g, nil
}

func (a *App) changeGroup(r Request) error {
	g, err := a.ownGroup(r.ID)
	if err != nil {
		return err
	}
	s := g.Settings
	s.Title, s.Description, s.Posting = cmp.Or(r.Name, s.Title), r.Text, cmp.Or(r.Posting, s.Posting)
	if r.Days != 0 {
		s.Days = r.Days
	}
	if r.Larger != 0 {
		s.Most = int(r.Larger)
	}
	if s.Kind == news.Private {
		if s.Members, err = persons(r.List); err != nil {
			return err
		}
	} else if s.Posters, err = persons(r.List); err != nil {
		return err
	}
	return a.govern("newgroup", g.Name, s.After(g.Settings))
}

func (a *App) removeGroup(name string) error {
	g, err := a.ownGroup(name)
	if err != nil {
		return err
	}
	if err := a.govern("rmgroup", name, g.Settings); err != nil {
		return err
	}
	return a.subscribe(name, false)
}

// renewSettings signs the settings of own groups again if that was done by a
// device that is gone: nobody who does not have them yet would take them.
func (a *App) renewSettings() {
	me, ok := a.group.Me()
	if !ok || !a.group.Certified() {
		return
	}
	for _, g := range a.news.Groups() {
		if g.Owner != me.ID || !g.Known {
			continue
		}
		key, _ := a.news.Control(g.Name)
		if e, ok := a.news.Get(key); ok {
			if s, known := me.Statements[e.Device]; known && s.Removed {
				what := "newgroup"
				if g.Removed {
					what = "rmgroup"
				}
				if err := a.govern(what, g.Name, g.Settings); err != nil {
					a.log.Warn("cannot renew the settings of a group", "err", err)
				}
			}
		}
	}
}

func (a *App) sendNewest(l *link.Link, ch link.Channel, extra []byte) {
	p, ok := a.newsPeer(l.Peer)
	g, here := a.news.Group(string(extra))
	if !ok || !here || g.Removed || !p.Own && !g.Member(p.Person) {
		return
	}
	list := a.news.Entries(g.Name)
	slices.SortFunc(list, func(x, y *news.Entry) int { return y.Date.Compare(x.Date) })
	out := json.NewEncoder(ch)
	size := int64(0)
	n := 0
	for _, e := range list {
		if n >= mostNewest {
			return
		}
		if e.Follows || size+e.Size > newestBytes {
			continue // a smaller one may still fit
		}
		size += e.Size
		n++
		if x, err := a.news.Post(e.Key); err == nil && out.Encode(x.Raw) != nil {
			return
		}
	}
}

// newest looks into a group on another device.
func (a *App) newest(group string) ([]post.Post, error) {
	a.mu.Lock()
	f := a.found[group]
	a.mu.Unlock()
	if f == nil {
		return nil, errors.New("no device that is connected has that group")
	}
	var last error = errors.New("no device that is connected has that group")
	for d := range f.at {
		ch, err := a.node.Open(d, newestService, []byte(group))
		if err != nil {
			last = err
			continue
		}
		stop := time.AfterFunc(time.Minute, func() { ch.Close() })
		in := json.NewDecoder(io.LimitReader(ch, 2*newestBytes))
		var out []post.Post
		for range mostNewest {
			var raw []byte
			if in.Decode(&raw) != nil {
				break
			}
			if p, err := post.Parse(raw); err == nil && p.Group == group && p.Control == "" && f.MayHavePosted(p.Author) {
				out = append(out, p)
			}
		}
		stop.Stop()
		ch.Close()
		return out, nil
	}
	return nil, last
}
