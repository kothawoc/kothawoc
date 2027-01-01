package news

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/person"
	"personalsync/post"
)

func ok(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type human struct {
	name string
	key  ed25519.PrivateKey
	id   person.ID
}

type node struct {
	t    testing.TB
	who  *human
	key  ed25519.PrivateKey
	id   identity.ID
	s    person.Statement
	st   *Store
	dir  string
	now  func() time.Time
	pass *Passer
	max  int64
}

func key(t testing.TB) ed25519.PrivateKey {
	k, err := person.NewKey()
	ok(t, err)
	return k
}

func newHuman(t testing.TB, name string) *human {
	k := key(t)
	return &human{name, k, person.Of(k)}
}

// world knows whose devices are whose, as the address books of all do.
type world struct {
	mu    sync.Mutex
	nodes map[identity.ID]*node
}

func (w *world) device(t testing.TB, who *human) *node {
	k := key(t)
	n := &node{t: t, who: who, key: k, id: identity.ID(person.Of(k)), dir: t.TempDir(), now: time.Now}
	n.s = person.Sign(who.key, n.id, false, time.Now().Add(-1000*time.Hour))
	n.open()
	w.mu.Lock()
	w.nodes[n.id] = n
	w.mu.Unlock()
	n.pass = &Passer{Self: n.id, Store: n.st, Log: slog.New(slog.DiscardHandler), May: func(d identity.ID) (Peer, bool) {
		w.mu.Lock()
		defer w.mu.Unlock()
		o := w.nodes[d]
		return Peer{Device: d, Person: o.who.id, Own: o.who == who}, true
	}}
	return n
}

func (n *node) open() {
	n.t.Helper()
	d, err := disk.Plain(n.dir)
	ok(n.t, err)
	n.st, err = Open(d, Options{Now: func() time.Time { return n.now() }, Limit: func() int64 {
		if n.max > 0 {
			return n.max
		}
		return 1 << 40
	}})
	ok(n.t, err)
	n.t.Cleanup(func() { n.st.Close() })
}

func (n *node) make(p post.Post) post.Post {
	n.t.Helper()
	p.Name = n.who.name
	if p.Control == "" && p.Text == "" {
		p.Text = "text"
	}
	q, err := post.New(p, n.key, n.s)
	ok(n.t, err)
	return q
}

func (n *node) add(p post.Post) (post.Post, error) {
	p = n.make(p)
	_, err := n.st.Add(p)
	return p, err
}

func (n *node) govern(name, what string, s Settings) post.Post {
	n.t.Helper()
	text, err := s.Text()
	ok(n.t, err)
	p, err := n.add(post.Post{Group: name, Control: what + " " + name, Subject: "cmsg", Text: text})
	ok(n.t, err)
	return p
}

func (n *node) carry(names ...string) {
	n.t.Helper()
	m := map[string]Keep{}
	for _, x := range names {
		m[x] = Keep{}
	}
	ok(n.t, n.st.SetCarried(m))
}

// has is what is in a group: the texts of the posts, sorted.
func (n *node) has(name string) []string {
	var out []string
	for _, e := range n.st.Entries(name) {
		p, err := n.st.parse(e.Key)
		if err != nil {
			n.st.mu.Lock()
			if n.st.entries[e.Key] == e { // and was not deleted just now
				n.t.Error(err)
			}
			n.st.mu.Unlock()
			continue
		}
		out = append(out, p.Text)
	}
	slices.Sort(out)
	return out
}

// connect passes posts both ways until the returned function is called.
func connect(a, b *node) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	one := func(from, to *node) {
		wg.Go(func() {
			for ctx.Err() == nil {
				x, y := net.Pipe()
				wg.Go(func() { from.pass.Serve(to.id, x) })
				if err := to.pass.Pull(ctx, from.id, y); err != nil && ctx.Err() == nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) {
					to.t.Errorf("pull: %v", err)
					return
				}
			}
		})
	}
	one(a, b)
	one(b, a)
	return func() { cancel(); wg.Wait() }
}

func until(t testing.TB, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatal("did not happen: ", what)
}

func from(n *node) Peer { return Peer{Device: n.id, Person: n.who.id} }

func nameOf(t testing.TB, h *human, s string) string {
	n, err := Name(h.id, s)
	ok(t, err)
	return n
}

func TestNames(t *testing.T) {
	h := newHuman(t, "a")
	n := nameOf(t, h, "holidays-2027")
	if o, ok := OwnerOf(n); !ok || o != h.id {
		t.Error(n)
	}
	for _, s := range []string{"", "Holidays", "a b", "../x", "a.b", "-a", strings.Repeat("a", 41)} {
		if _, err := Name(h.id, s); err == nil {
			t.Error("allowed", s)
		}
		if _, ok := OwnerOf(h.id.String() + "." + s); ok {
			t.Error("allowed", s)
		}
	}
	if _, ok := OwnerOf(strings.ToUpper(n)); ok {
		t.Error("two ways to write one name")
	}
}

// Posts go from friend to friend. Path says which way they went.
func TestPassOn(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	anna, ben, carl := newHuman(t, "Anna"), newHuman(t, "Ben"), newHuman(t, "Carl")
	a, b, c := w.device(t, anna), w.device(t, ben), w.device(t, carl)
	g := nameOf(t, anna, "g")
	for _, n := range []*node{a, b, c} {
		n.carry(g)
	}
	set := a.govern(g, "newgroup", Settings{Kind: Public, Title: "G"})
	for _, n := range []*node{b, c} { // as the app does when somebody subscribes
		_, err := n.st.Accept(WithPath([]string{Short(a.id), posted}, set.Raw), from(a))
		ok(t, err)
	}
	one, err := a.add(post.Post{Group: g, Text: "one"})
	ok(t, err)
	defer connect(a, b)()
	defer connect(b, c)()
	until(t, "at the friend of a friend", func() bool { return len(c.has(g)) == 1 })
	e := c.st.Entries(g)[0]
	if want := []string{Short(b.id), Short(a.id), posted}; !slices.Equal(e.Path, want) {
		t.Error(e.Path)
	}
	if r, err := c.st.Outgoing(e.Key, c.id); err != nil || !bytes.HasPrefix(r, []byte("Path: "+Short(c.id)+"!"+Short(b.id))) {
		t.Error(string(r), err)
	}
	// While linked, an answer goes back at once, and so does a deletion.
	_, err = c.add(post.Post{Group: g, Text: "two", References: []string{one.ID}})
	ok(t, err)
	until(t, "answered", func() bool { return len(a.has(g)) == 2 })
	_, err = b.add(post.Post{Group: g, Control: "cancel <" + one.ID + ">"}) // by somebody else
	ok(t, err)
	_, err = c.add(post.Post{Group: g, Text: "three"})
	ok(t, err)
	until(t, "third", func() bool { return len(a.has(g)) == 3 })
	_, err = a.add(post.Post{Group: g, Control: "cancel <" + one.ID + ">"})
	ok(t, err)
	until(t, "deleted everywhere", func() bool {
		return fmt.Sprint(a.has(g), b.has(g), c.has(g)) == "[three two] [three two] [three two]"
	})
	if _, err := c.st.Accept(WithPath([]string{Short(b.id)}, one.Raw), from(b)); !errors.Is(err, ErrDeleted) {
		t.Error("came back", err)
	}
	// The owner removes the group.
	a.govern(g, "rmgroup", Settings{Kind: Public, Title: "G"})
	until(t, "removed everywhere", func() bool {
		x, _ := c.st.Group(g)
		return x.Removed && len(a.has(g))+len(b.has(g))+len(c.has(g)) == 0
	})
	if _, err := b.add(post.Post{Group: g, Text: "late"}); err == nil {
		t.Error("posted to a group that is gone")
	}
}

// What the owner decides counts, whoever hands it over.
func TestRules(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	anna, ben, eve := newHuman(t, "Anna"), newHuman(t, "Ben"), newHuman(t, "Eve")
	a, b, e := w.device(t, anna), w.device(t, ben), w.device(t, eve)
	g, h := nameOf(t, anna, "g"), nameOf(t, anna, "private")
	for _, n := range []*node{a, b, e} {
		n.carry(g, h)
	}
	give := func(from *node, p post.Post) error { // to Anna
		_, err := a.st.Accept(WithPath([]string{Short(from.id), posted}, p.Raw), Peer{Device: from.id, Person: from.who.id})
		return err
	}
	a.govern(g, "newgroup", Settings{Kind: Public, Title: "G", Posting: Named, Posters: []person.ID{ben.id}, Most: 2000, Days: 10})
	a.govern(h, "newgroup", Settings{Kind: Private, Title: "H", Members: []person.ID{ben.id}})
	set, err := Settings{Kind: Public, Title: "Eve's"}.Text()
	ok(t, err)
	for what, p := range map[string]post.Post{
		"a post by nobody named": e.make(post.Post{Group: g}),
		"a post in private":      e.make(post.Post{Group: h}),
		"settings":               e.make(post.Post{Group: g, Control: "newgroup " + g, Text: set}),
		"a removal":              e.make(post.Post{Group: g, Control: "rmgroup " + g, Text: set}),
		"a deletion":             e.make(post.Post{Group: g, Control: "cancel <x@y>"}),
		"another command":        b.make(post.Post{Group: g, Control: "sendme x"}),
		"a large one":            b.make(post.Post{Group: g, Text: strings.Repeat("x", 3000)}),
		"an old one":             b.make(post.Post{Group: g, Date: time.Now().Add(-11 * 24 * time.Hour)}),
		"one from the future":    b.make(post.Post{Group: g, Date: time.Now().Add(25 * time.Hour)}),
		"an unknown group":       b.make(post.Post{Group: nameOf(t, anna, "x")}),
	} {
		who := b
		if p.Author == eve.id {
			who = e
		}
		if give(who, p) == nil {
			t.Error("took", what)
		}
	}
	mine := b.make(post.Post{Group: h})
	if _, err := a.st.Accept(WithPath([]string{Short(e.id)}, mine.Raw), from(e)); err == nil {
		t.Error("took a private post from somebody who is no member")
	}
	ok(t, give(b, mine))
	ok(t, give(b, b.make(post.Post{Group: g})))
	if a.st.Entries(g)[0].Path[1] == mismatch {
		t.Error("honest, but marked")
	}
	// Eve passes on what is not hers to change, and lies about the way.
	p := b.make(post.Post{Group: g, Text: "by Ben"})
	if _, err := a.st.Accept(WithPath([]string{Short(e.id)}, bytes.Replace(p.Raw, []byte("by Ben"), []byte("by Bem"), 1)), from(e)); err == nil {
		t.Error("took a changed post")
	}
	_, err = a.st.Accept(WithPath([]string{Short(b.id), posted}, p.Raw), from(e))
	ok(t, err)
	if x := a.st.Entries(g)[1]; !slices.Equal(x.Path[:3], []string{Short(e.id), mismatch, Short(b.id)}) {
		t.Error("she is not on the path", x.Path)
	}
	// The kind stays.
	text, err := Settings{Kind: Public, Title: "H"}.Text()
	ok(t, err)
	if _, err := a.add(post.Post{Group: h, Control: "newgroup " + h, Text: text}); err == nil {
		t.Error("made a private group public")
	}
	// An old message does not undo a newer one.
	if _, err := a.add(post.Post{Group: g, Control: "newgroup " + g, Text: set, Date: time.Now().Add(-time.Hour)}); !errors.Is(err, ErrOld) {
		t.Error("old settings count", err)
	}
	// Answers only.
	a.govern(g, "newgroup", Settings{Kind: Public, Title: "G", Posting: Replies})
	if give(b, b.make(post.Post{Group: g})) == nil {
		t.Error("began a thread")
	}
	ok(t, give(b, b.make(post.Post{Group: g, References: []string{p.ID}})))
	// Flooding.
	at := time.Now().Add(-time.Hour)
	a.govern(g, "newgroup", Settings{Kind: Public, Title: "G"})
	for i := range mostDaily {
		a.st.groups[g].daily[day(eve.id, at)] = i + 1
	}
	if err := give(e, e.make(post.Post{Group: g, Date: at})); !errors.Is(err, ErrFull) {
		t.Error(err)
	}
}

// Nobody but members hears anything about a private group.
func TestPrivate(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	anna, ben, eve := newHuman(t, "Anna"), newHuman(t, "Ben"), newHuman(t, "Eve")
	a, a2, b, e := w.device(t, anna), w.device(t, anna), w.device(t, ben), w.device(t, eve)
	g := nameOf(t, anna, "secret")
	for _, n := range []*node{a, a2, b, e} {
		n.carry(g)
	}
	set := a.govern(g, "newgroup", Settings{Kind: Private, Title: "Secret", Members: []person.ID{ben.id}})
	if _, err := e.st.Accept(WithPath([]string{Short(a.id)}, set.Raw), from(a)); err != nil {
		t.Fatal("she could have it from elsewhere", err)
	}
	_, err := b.st.Accept(WithPath([]string{Short(a.id)}, set.Raw), from(a))
	ok(t, err)
	_, err = a.add(post.Post{Group: g, Text: "hush"})
	ok(t, err)
	if _, wanted, _ := a.st.cursor(from(e)); len(wanted) != 0 {
		t.Error("asks Eve about it")
	}
	defer connect(a, e)()
	defer connect(a, a2)()
	defer connect(a, b)()
	until(t, "with the member and the own device", func() bool { return len(b.has(g)) == 1 && len(a2.has(g)) == 1 })
	time.Sleep(50 * time.Millisecond)
	if len(e.has(g)) != 0 {
		t.Error("Eve has it")
	}
	if l, _ := a.st.after(g, 0, 10, from(e)); len(l) != 0 {
		t.Error("offered to Eve")
	}
	// Eve is let in, and gets what there is. Ben is removed, and gets nothing more.
	a.govern(g, "newgroup", Settings{Kind: Private, Title: "Secret", Members: []person.ID{eve.id}})
	until(t, "the new member has it", func() bool { return len(e.has(g)) == 1 })
	_, err = a.add(post.Post{Group: g, Text: "without Ben"})
	ok(t, err)
	until(t, "new one", func() bool { return len(e.has(g)) == 2 && len(a2.has(g)) == 2 })
	if len(b.has(g)) != 1 {
		t.Error("Ben has it too")
	}
}

func TestLostDevice(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	anna, ben := newHuman(t, "Anna"), newHuman(t, "Ben")
	a, b := w.device(t, anna), w.device(t, ben)
	g := nameOf(t, anna, "g")
	a.carry(g)
	a.govern(g, "newgroup", Settings{Kind: Public, Title: "G"})
	old, at := b.make(post.Post{Group: g, Text: "before", Date: time.Now().Add(-time.Hour)}), time.Now()
	stop := person.Sign(ben.key, b.id, true, at.Add(-time.Minute))
	give := func(p post.Post) error {
		_, err := a.st.Accept(WithPath([]string{Short(b.id)}, p.Raw), from(b))
		return err
	}
	a.st.Removed(stop) // of somebody who has written nothing here
	if len(a.st.gone) != 0 {
		t.Error("remembers strangers")
	}
	ok(t, give(old))
	ok(t, give(b.make(post.Post{Group: g, Text: "thief"})))
	a.st.Removed(stop)
	if s := fmt.Sprint(a.has(g)); s != "[before]" {
		t.Error(s)
	}
	if give(b.make(post.Post{Group: g})) == nil || give(b.make(post.Post{Group: g, Date: at.Add(-time.Hour), Control: "cancel <" + old.ID + ">"})) == nil {
		t.Error("the thief may still do things")
	}
	if l := a.st.goneIn(g); len(l) != 1 {
		t.Error("does not tell others", l)
	}
	a.st.Close()
	a.open()
	if len(a.st.gone) != 1 {
		t.Error("forgotten")
	}
}

func TestRestart(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	a := w.device(t, newHuman(t, "Anna"))
	g, h := nameOf(t, a.who, "g"), nameOf(t, a.who, "h")
	a.carry(g, h)
	a.govern(g, "newgroup", Settings{Kind: Public, Title: "G", Days: Forever})
	a.govern(h, "newgroup", Settings{Kind: Private, Title: "H"})
	a.govern(h, "rmgroup", Settings{Kind: Private, Title: "H"})
	var last post.Post
	for i := range 5 {
		var err error
		last, err = a.add(post.Post{Group: g, Text: fmt.Sprint(i)})
		ok(t, err)
	}
	_, err := a.add(post.Post{Group: g, Control: "cancel <" + last.ID + ">"})
	ok(t, err)
	check := func(what string) {
		t.Helper()
		a.carry(g, h)
		x, _ := a.st.Group(g)
		y, _ := a.st.Group(h)
		if s := fmt.Sprint(a.has(g)); s != "[0 1 2 3]" || x.Settings.Title != "G" || !y.Removed || !y.Known || y.Settings.Kind != Private {
			t.Errorf("%s: %s %+v %+v", what, s, x, y)
		}
		if _, err := a.st.Add(last); !errors.Is(err, ErrDeleted) {
			t.Error(what, "a deleted post came back", err)
		}
	}
	epoch := a.st.epoch
	a.st.Close()
	a.open()
	check("after a restart")
	if a.st.epoch != epoch {
		t.Error("others have to offer all again")
	}
	a.st.Close()
	d, err := disk.Plain(a.dir)
	ok(t, err)
	ok(t, disk.Put(d, tmpDir, indexFile, []byte("nonsense\n")))
	a.open()
	check("after losing the index")
	if a.st.epoch == epoch {
		t.Error("others think that they have seen it")
	}
	a.st.Close()
	ok(t, d.Remove(indexFile))
	a.open()
	check("without an index")
	size := a.st.Size()
	a.st.Close()
	ok(t, d.MkdirAll("posts/ab"))
	ok(t, disk.Put(d, tmpDir, "posts/ab/abcdef.eml", []byte("left behind")))
	a.open()
	if _, err := d.Lstat("posts/ab/abcdef.eml"); err == nil || a.st.Size() != size {
		t.Error("not tidied")
	}
	a.carry(h)
	a.carry(g, h)
	if len(a.has(g)) != 0 {
		t.Error("still there after it was dropped")
	}
}

// A device whose data was put back from a copy has got less far than others remember.
func TestPlaceAhead(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	anna := newHuman(t, "Anna")
	a, b := w.device(t, anna), w.device(t, newHuman(t, "Ben"))
	g := nameOf(t, anna, "g")
	a.carry(g)
	b.carry(g)
	set := a.govern(g, "newgroup", Settings{Kind: Public, Title: "G"})
	_, err := b.st.Accept(WithPath([]string{Short(a.id), posted}, set.Raw), from(a))
	ok(t, err)
	_, _, again := b.st.cursor(from(a))
	ok(t, b.st.reached(a.id, a.st.epoch, g, 1000, again))
	_, err = a.add(post.Post{Group: g, Text: "new"})
	ok(t, err)
	defer connect(a, b)()
	until(t, "there", func() bool { return len(b.has(g)) == 1 })
}

func TestLimits(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	a := w.device(t, newHuman(t, "Anna"))
	g := nameOf(t, a.who, "g")
	a.carry(g)
	a.govern(g, "newgroup", Settings{Kind: Public, Title: "G", Days: 10})
	start := time.Now()
	var first post.Post
	for i := range 9 {
		p, err := a.add(post.Post{Group: g, Text: fmt.Sprint(i), Date: start.Add(time.Duration(i-9) * 24 * time.Hour)})
		ok(t, err)
		if i == 0 {
			first = p
		}
	}
	a.now = func() time.Time { return start.Add(108 * time.Hour) }
	ok(t, a.st.Expire())
	if s := fmt.Sprint(a.has(g)); s != "[4 5 6 7 8]" {
		t.Error(s)
	}
	if _, err := a.st.Add(first); !errors.Is(err, ErrOld) {
		t.Error(err)
	}
	ok(t, a.st.SetCarried(map[string]Keep{g: {Days: 30}})) // longer than the owner says
	_, err := a.st.Add(first)
	ok(t, err)
	a.max = a.st.Size() - 1
	ok(t, a.st.Expire())
	if s := a.has(g); len(s) == 0 || slices.Contains(s, "0") || a.st.Size() > a.max {
		t.Error(s)
	}
	if _, err := a.st.Add(first); !errors.Is(err, ErrOld) {
		t.Error("what was deleted for space is fetched again", err)
	}
	if x, _ := a.st.Group(g); !x.Known {
		t.Error("lost the settings")
	}
}

// Many people with several devices, who come and go, write, answer, delete and
// change the settings. In the end all who should have a post do, and nobody else.
// Somebody who may no longer post deletes a post. That has to get past a device
// that never had it.
func TestDeletePastOthers(t *testing.T) {
	for _, kind := range []string{Public, Private} {
		w := &world{nodes: map[identity.ID]*node{}}
		olga, ben, carl, eve := newHuman(t, "olga"), newHuman(t, "ben"), newHuman(t, "carl"), newHuman(t, "eve")
		owner, writer, between, far := w.device(t, olga), w.device(t, ben), w.device(t, carl), w.device(t, olga)
		name := nameOf(t, olga, "g")
		all := []*node{owner, writer, between, far}
		s := Settings{Kind: kind, Title: "T", Posting: Named, Posters: []person.ID{ben.id}}
		if kind == Private {
			s.Members = []person.ID{ben.id, carl.id}
		}
		give := func(p post.Post, to ...*node) {
			t.Helper()
			for _, n := range to {
				_, err := n.st.Accept(WithPath([]string{Short(owner.id)}, p.Raw), from(owner))
				ok(t, err)
			}
		}
		for _, n := range all {
			n.carry(name)
		}
		c := owner.govern(name, "newgroup", s)
		give(c, writer, between, far)
		p, err := writer.add(post.Post{Group: name, Text: "wrong"})
		ok(t, err)
		give(p, owner, far)
		now := s
		now.Posting, now.Posters = Owner, nil
		c = owner.govern(name, "newgroup", now.After(s))
		give(c, writer, between, far)
		x, err := writer.add(post.Post{Group: name, Control: "cancel <" + p.ID + ">"})
		ok(t, err)
		give(x, between, far)
		if l := far.has(name); slices.Contains(l, "wrong") {
			t.Error(kind, "still there", l)
		}
		// Somebody who never could post cannot fill the group with that.
		if _, err := w.device(t, eve).st.Add(p); err == nil {
			t.Error("added without the group")
		}
		strange := w.device(t, eve).make(post.Post{Group: name, Control: "cancel <" + p.ID + ">"})
		if _, err := between.st.Accept(WithPath([]string{Short(owner.id)}, strange.Raw), from(owner)); err == nil {
			t.Error(kind, "took the deletion of a stranger")
		}
	}
}

func TestMany(t *testing.T) {
	seeds := 6
	if testing.Short() {
		seeds = 2
	}
	for i := range seeds {
		seed := rand.Uint64()
		t.Run(fmt.Sprint(seed), func(t *testing.T) { t.Parallel(); many(t, rand.New(rand.NewPCG(seed, uint64(i)))) })
	}
}

func many(t *testing.T, r *rand.Rand) {
	w := &world{nodes: map[identity.ID]*node{}}
	var people []*human
	var nodes []*node
	devices := map[*human][]*node{}
	for i := range 8 {
		h := newHuman(t, fmt.Sprint("p", i))
		people = append(people, h)
		for range 1 + r.IntN(3) {
			n := w.device(t, h)
			nodes = append(nodes, n)
			devices[h] = append(devices[h], n)
		}
	}
	// Friends in a ring, so that all are connected, and some more.
	friends := map[[2]*human]bool{}
	for i, h := range people {
		friends[[2]*human{h, people[(i+1)%len(people)]}] = true
		if o := people[r.IntN(len(people))]; o != h && !friends[[2]*human{o, h}] {
			friends[[2]*human{h, o}] = true
		}
	}
	pub, priv := nameOf(t, people[0], "public"), nameOf(t, people[1], "private")
	members := []*human{people[0], people[2], people[3]} // next to each other, besides the owner
	kinds := func(name string) (*human, Settings) {
		s := Settings{Kind: Public, Title: "T", Description: fmt.Sprint(r.IntN(1000)), Posting: []string{Everyone, Everyone, Named}[r.IntN(3)], Posters: []person.ID{people[r.IntN(8)].id}}
		if name == pub {
			return people[0], s
		}
		s.Kind = Private
		for _, h := range members {
			s.Members = append(s.Members, h.id)
		}
		return people[1], s
	}
	for _, n := range nodes {
		n.carry(pub, priv)
	}
	for _, name := range []string{pub, priv} {
		h, s := kinds(name)
		s.Posting = Everyone
		c := devices[h][0].govern(name, "newgroup", s)
		for _, n := range nodes {
			if name == pub || n.who == h || slices.Contains(members, n.who) {
				_, err := n.st.Accept(WithPath([]string{Short(devices[h][0].id)}, c.Raw), from(devices[h][0]))
				ok(t, err)
			}
		}
	}
	type edge [2]*node
	var edges []edge
	for _, h := range people {
		for i, n := range devices[h][1:] {
			edges = append(edges, edge{devices[h][i], n})
		}
	}
	for f := range friends {
		edges = append(edges, edge{devices[f[0]][r.IntN(len(devices[f[0]]))], devices[f[1]][r.IntN(len(devices[f[1]]))]})
	}
	up := map[edge]func(){}
	type made struct {
		post.Post
		by *human
	}
	posts, cancelled := map[string][]made{}, map[string]bool{}
	for range 250 {
		n := nodes[r.IntN(len(nodes))]
		name := []string{pub, priv}[r.IntN(2)]
		switch k := r.IntN(20); {
		case k < 6:
			e := edges[r.IntN(len(edges))]
			if stop := up[e]; stop != nil {
				stop()
				delete(up, e)
			} else {
				up[e] = connect(e[0], e[1])
			}
		case k < 15:
			p := post.Post{Group: name, Text: fmt.Sprint(len(posts[name]), " by ", n.who.name)}
			if l := posts[name]; len(l) > 0 && r.IntN(2) == 0 {
				p.References = []string{l[r.IntN(len(l))].ID}
			}
			if p, err := n.add(p); err == nil {
				posts[name] = append(posts[name], made{p, n.who})
			}
		case k < 18:
			if l := posts[name]; len(l) > 0 {
				p := l[r.IntN(len(l))]
				owner, _ := kinds(name)
				by := devices[p.by]
				if r.IntN(3) == 0 {
					by = devices[owner]
				}
				if _, err := by[r.IntN(len(by))].add(post.Post{Group: name, Control: "cancel <" + p.ID + ">"}); err == nil {
					cancelled[p.Text+name] = true
				}
			}
		case k < 19:
			h, s := kinds(name)
			n := devices[h][r.IntN(len(devices[h]))]
			old, _ := n.st.Group(name)
			n.govern(name, "newgroup", s.After(old.Settings))
		default:
			time.Sleep(time.Duration(r.IntN(20)) * time.Millisecond)
		}
	}
	for _, e := range edges {
		if up[e] == nil {
			up[e] = connect(e[0], e[1])
		}
	}
	defer func() {
		for _, stop := range up {
			stop()
		}
	}()
	problem := ""
	check := func() bool {
		for _, name := range []string{pub, priv} {
			owner, _ := kinds(name)
			var newest Group
			for _, n := range devices[owner] {
				if g, _ := n.st.Group(name); g.Changed.After(newest.Changed) {
					newest = g
				}
			}
			for _, n := range nodes {
				have := n.has(name)
				if name == priv && n.who != owner && !slices.Contains(members, n.who) {
					if g, _ := n.st.Group(name); len(have) > 0 || g.Known {
						t.Fatal("somebody has what is private")
					}
					continue
				}
				if g, _ := n.st.Group(name); g.Settings.Description != newest.Settings.Description {
					problem = fmt.Sprint(n.who.name, " has other settings")
					return false
				}
				for _, p := range posts[name] {
					has := slices.Contains(have, p.Text)
					if may, _ := newest.MayPost(p.by.id); cancelled[p.Text+name] && has || !cancelled[p.Text+name] && may && !has {
						problem = fmt.Sprintf("%s %s %q: has %v, deleted %v", name[57:], n.who.name, p.Text, has, cancelled[p.Text+name])
						return false
					}
				}
			}
		}
		return true
	}
	for end := time.Now().Add(20 * time.Second); !check(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(problem)
		}
	}
}

// What a thief deletes comes back once the device is known to be lost.
func TestThiefDeletes(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	anna, ben := newHuman(t, "Anna"), newHuman(t, "Ben")
	a, a2, b := w.device(t, anna), w.device(t, anna), w.device(t, ben)
	g := nameOf(t, anna, "g")
	a.carry(g)
	a2.carry(g)
	set := a.govern(g, "newgroup", Settings{Kind: Public, Title: "G"})
	old := b.make(post.Post{Group: g, Text: "before", Date: time.Now().Add(-time.Hour)})
	give := func(n *node, p post.Post) error {
		_, err := n.st.Accept(WithPath([]string{Short(b.id)}, p.Raw), from(b))
		return err
	}
	ok(t, give(a2, set))
	ok(t, give(a, old))
	ok(t, give(a2, old))
	ok(t, give(a, b.make(post.Post{Group: g, Control: "cancel <" + old.ID + ">"})))
	if len(a.has(g)) != 0 {
		t.Fatal("not deleted")
	}
	a.st.Removed(person.Sign(ben.key, b.id, true, time.Now().Add(-time.Minute)))
	defer connect(a2, a)()
	until(t, "the post is back", func() bool { return fmt.Sprint(a.has(g)) == "[before]" })
}

// The same when the address book is the first to know of the lost device.
func TestLostDeviceOfFriend(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	anna, ben := newHuman(t, "Anna"), newHuman(t, "Ben")
	a, b := w.device(t, anna), w.device(t, ben)
	g := nameOf(t, anna, "g")
	a.carry(g)
	a.govern(g, "newgroup", Settings{Kind: Public, Title: "G"})
	for text, at := range map[string]time.Time{"before": time.Now().Add(-time.Hour), "thief": time.Now()} {
		_, err := a.st.Accept(WithPath([]string{Short(b.id)}, b.make(post.Post{Group: g, Text: text, Date: at}).Raw), from(b))
		ok(t, err)
	}
	stop := person.Sign(ben.key, b.id, true, time.Now().Add(-time.Minute))
	a.st.o.Gone = func(id person.ID) []person.Statement {
		if id == ben.id {
			return []person.Statement{stop}
		}
		return nil
	}
	a.st.Kick()
	if s := fmt.Sprint(a.has(g)); s != "[before]" {
		t.Error(s)
	}
}

// Somebody who may only delete cannot fill the space of others with that.
func TestLargeDeletion(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	anna, ben := newHuman(t, "Anna"), newHuman(t, "Ben")
	a, b := w.device(t, anna), w.device(t, ben)
	g := nameOf(t, anna, "g")
	a.carry(g)
	a.govern(g, "newgroup", Settings{Kind: Private, Title: "G", Posting: Owner, Members: []person.ID{ben.id}, Most: 1000})
	for text, good := range map[string]bool{"": true, strings.Repeat("x", 200_000): false} {
		p := b.make(post.Post{Group: g, Control: "cancel <x@y>", Text: text})
		if _, err := a.st.Accept(WithPath([]string{Short(b.id)}, p.Raw), from(b)); (err == nil) != good {
			t.Error(len(text), err)
		}
	}
}

// A device that was removed and then added again can write again.
func TestDeviceIsBack(t *testing.T) {
	w := &world{nodes: map[identity.ID]*node{}}
	anna, ben := newHuman(t, "Anna"), newHuman(t, "Ben")
	a, b := w.device(t, anna), w.device(t, ben)
	g := nameOf(t, anna, "g")
	a.carry(g)
	a.govern(g, "newgroup", Settings{Kind: Public, Title: "G"})
	give := func(text string) error {
		_, err := a.st.Accept(WithPath([]string{Short(b.id)}, b.make(post.Post{Group: g, Text: text}).Raw), from(b))
		return err
	}
	ok(t, give("first"))
	gone := person.Sign(ben.key, b.id, true, time.Now().Add(-2*time.Minute))
	a.st.Removed(gone)
	if give("thief") == nil {
		t.Error("took a post with the old statement")
	}
	b.s = person.Sign(ben.key, b.id, false, time.Now().Add(-time.Minute))
	ok(t, give("back"))
	a.st.Kick()
	a.st.Close()
	a.open()
	a.st.gone = map[identity.ID]person.Statement{}
	a.carry(g)
	a.st.Removed(gone) // heard only now
	if s := fmt.Sprint(a.has(g)); s != "[back]" {
		t.Error(s)
	}
}
