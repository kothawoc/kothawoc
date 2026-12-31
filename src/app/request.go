package app

import (
	"cmp"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-vcard"

	"personalsync/group"
	"personalsync/identity"
	"personalsync/link"
	"personalsync/person"
	"personalsync/post"
)

// Asking somebody to connect who is only known from a post. The request is sealed
// for the device that wrote the post, and goes back the way that came, from friend
// to friend. Those in between see whom it is for, but not whom it is from or what
// it says. It lets nobody in: the other person is asked.

const (
	askService  = "request@personalsync.v1"
	asksFile    = "passing.json" // requests that this device still has to pass on; not synced
	requestsDir = "people/requests"
	askFor      = 7 * 24 * time.Hour
	mostSealed  = 64 << 10
	mostPassing = 200
	mostAsks    = 50 // for the user to answer
	mostFrom    = 20 // of one device, for one day
	askIntro    = "personalsync request to connect v1\n"
)

// passing is a request on its way.
type passing struct {
	ID     string        `json:"id"`
	To     identity.ID   `json:"to"`
	Route  []identity.ID `json:"route"` // what is left of the way
	Until  time.Time     `json:"until"`
	Sealed []byte        `json:"sealed"`
}

// asking is what is sealed.
type asking struct {
	cardMessage
	From identity.ID `json:"from"`
	Text string      `json:"text"`
	Time time.Time   `json:"time"`
	Sig  []byte      `json:"sig,omitempty"`
}

func (m asking) signed(to identity.ID) []byte {
	m.Sig = nil
	b, _ := json.Marshal(m)
	return append(append([]byte(askIntro), to[:]...), b...)
}

// Asked is a request that the user has to answer.
type Asked struct {
	ID         string    `json:"id"` // of the person
	Name       string    `json:"name"`
	Text       string    `json:"text"`
	Time       time.Time `json:"time"`
	Card       string    `json:"card"`
	Statements []string  `json:"statements"`
}

func (a *App) loadPassing() (l []passing) {
	a.Profile.Load(asksFile, &l)
	return slices.DeleteFunc(l, func(p passing) bool { return time.Now().After(p.Until) })
}

// askToConnect asks who wrote a post.
func (a *App) askToConnect(name, key, text string) error {
	e, ok := a.news.Get(key)
	if !ok || e.Group != name {
		return errors.New("that post is gone")
	}
	me, ok := a.group.Person()
	if !ok || !a.group.Certified() {
		return errNoCard
	}
	if e.Author == me {
		return errors.New("that is you")
	}
	if _, already := a.trustedPerson(e.Author); already && len(a.friendLinks(a.persons.Get(e.Author))) > 0 {
		return errors.New("you are connected already")
	}
	p, err := a.news.Post(key)
	if err != nil {
		return err
	}
	card, err := a.myCard(false)
	if err != nil {
		return err
	}
	m := asking{cardMessage: card, From: a.Profile.ID, Text: clean(text, 500, true), Time: time.Now().UTC()}
	m.Sig = ed25519.Sign(a.Profile.Key, m.signed(e.Device))
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	sealed, err := e.Device.Seal(b)
	if err != nil {
		return err
	}
	if len(sealed) > mostSealed {
		return errors.New("your card is too large to be sent this way")
	}
	// The user wants to be connected, so this side is ticked now.
	if _, has := a.contacts()[e.Author]; !has {
		if err := a.strangerCard(p); err != nil {
			return err
		}
	}
	if err := a.record(p.Statement); err != nil {
		return err
	}
	if err := a.trust(e.Author, true); err != nil {
		return err
	}
	x := passing{ID: rand.Text(), To: e.Device, Until: time.Now().Add(askFor), Sealed: sealed}
	for _, h := range e.Path {
		if d, err := identity.ParseOnion(h + ".onion"); err == nil && d != e.Device && len(x.Route) < 64 {
			x.Route = append(x.Route, d)
		}
	}
	return a.passOn(&x)
}

// strangerCard makes a contact from what a post says about its author.
func (a *App) strangerCard(p post.Post) error {
	c := vcard.Card{}
	c.SetValue(vcard.FieldVersion, "4.0")
	c.SetValue(vcard.FieldFormattedName, cmp.Or(clean(p.Name, 100, false), "Unknown"))
	c.SetValue(group.PersonField, p.Author.String())
	c.AddValue(vcard.FieldKey, p.Statement.String())
	return a.keepCard(p.Author, c)
}

// passOn adds a request to those that wait, or tries again to pass those on.
func (a *App) passOn(x *passing) error {
	a.asksMu.Lock()
	defer a.asksMu.Unlock()
	l := a.loadPassing()
	n := len(l)
	if x != nil {
		if slices.ContainsFunc(l, func(p passing) bool { return p.ID == x.ID }) {
			return nil
		}
		if n >= mostPassing {
			return errors.New("too many requests are waiting")
		}
		l = append(l, *x)
		if err := a.Profile.Save(asksFile, l); err != nil {
			return err
		}
	}
	if len(l) > 0 {
		a.soon("requests", a.sendAsks)
	}
	return nil
}

// sendAsks passes on what it can. The rest waits for another link.
func (a *App) sendAsks() {
	a.asksMu.Lock()
	l := a.loadPassing()
	a.asksMu.Unlock()
	gone := map[string]bool{}
	for _, p := range l {
		for _, d := range a.nextHops(p) {
			q := p
			if i := slices.Index(p.Route, d); i >= 0 {
				q.Route = p.Route[i+1:]
			}
			if err := a.tellLarge(d, askService, q); err == nil {
				gone[p.ID] = true
				break
			} else if !errors.Is(err, errAway) {
				a.log.Info("a request to connect was not passed on", "err", err)
			}
		}
	}
	if len(gone) == 0 {
		return
	}
	a.asksMu.Lock()
	defer a.asksMu.Unlock()
	l = slices.DeleteFunc(a.loadPassing(), func(p passing) bool { return gone[p.ID] })
	if err := a.Profile.Save(asksFile, l); err != nil {
		a.log.Warn("cannot save requests", "err", err)
	}
}

// nextHops are linked devices that a request can go to, the best first.
func (a *App) nextHops(p passing) (out []identity.ID) {
	links := map[identity.ID]bool{}
	for _, l := range append(a.node.Links(), a.node.Friends()...) {
		links[l.Peer] = true
	}
	add := func(d identity.ID) {
		if links[d] && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	// The end of the way first: it may be shorter than the one that the post took.
	way := append(slices.Clone(p.Route), p.To)
	slices.Reverse(way)
	for _, d := range way {
		add(d)
		if who, ok := a.friendOf(d); ok { // another device of the same friend will do
			for x := range a.friendLinks(a.persons.Get(who)) {
				add(x)
			}
		}
	}
	return out
}

func (a *App) receiveAsk(l *link.Link, ch link.Channel, _ []byte) {
	defer time.AfterFunc(time.Minute, func() { ch.Close() }).Stop()
	text, err := readAll(ch, 3*mostSealed)
	var p passing
	if err == nil && json.Unmarshal([]byte(text), &p) != nil {
		err = errors.New("not understood")
	}
	if err == nil {
		err = a.takeAsk(l.Peer, p)
	}
	if err != nil {
		fmt.Fprint(ch, clean(err.Error(), 200, false))
		return
	}
	fmt.Fprint(ch, "ok")
}

func (a *App) takeAsk(from identity.ID, p passing) error {
	if len(p.Sealed) > mostSealed || len(p.Route) > 64 || len(p.ID) > 60 || p.ID == "" {
		return errors.New("not understood")
	}
	if now := time.Now(); now.After(p.Until) {
		return errors.New("too old")
	} else if p.Until.After(now.Add(askFor + tooEarly)) {
		p.Until = now.Add(askFor)
	}
	if !a.Profile.Trusted(from) {
		a.mu.Lock()
		day := from.Onion() + time.Now().Format("20060102")
		a.askCount[day]++
		many := a.askCount[day] > mostFrom
		a.mu.Unlock()
		if many {
			return errors.New("too many requests today")
		}
	}
	if p.To != a.Profile.ID {
		// One goes on only as far as the post came. That ends, as the way gets shorter.
		_, friend := a.friendOf(p.To)
		if len(p.Route) == 0 && !friend && !a.Profile.Trusted(p.To) {
			return errors.New("the way ends here")
		}
		return a.passOn(&p)
	}
	b, err := identity.Unseal(a.Profile.Key, p.Sealed)
	if err != nil {
		return err
	}
	var m asking
	if json.Unmarshal(b, &m) != nil {
		return errors.New("not understood")
	}
	id, c, list, err := m.check()
	if err != nil {
		return err
	}
	if !ed25519.Verify(m.From[:], m.signed(p.To), m.Sig) || !belongs(m.From, list) || time.Since(m.Time) > askFor+tooEarly {
		return errors.New("the request is not from the person on the card")
	}
	if me, _ := a.group.Person(); id == me || a.ignores(id) {
		return nil // nothing is said about being ignored
	}
	if q, ok := a.trustedPerson(id); ok { // the user has asked too
		for _, s := range list {
			if err := a.record(s); err != nil {
				return err
			}
		}
		a.log.Info("both have asked to connect", "person", a.personName(q.ID))
		return a.keepCard(id, c)
	}
	if len(a.files.List(requestsDir)) >= mostAsks {
		return errors.New("too many requests are waiting for an answer")
	}
	x := Asked{ID: id.String(), Name: clean(c.PreferredValue(vcard.FieldFormattedName), 60, false), Text: clean(m.Text, 500, true), Time: m.Time, Card: m.Card, Statements: m.Statements}
	if err := a.writeJSON(askFile(id), x); err != nil {
		return err
	}
	if a.o.Notify != nil {
		a.o.Notify(Note{ID: "request " + x.ID, Title: x.Name + " wants to connect", Text: x.Text})
	}
	return nil
}

func askFile(id person.ID) string { return path.Join(requestsDir, id.String()+".json") }

func (a *App) asked() []Asked {
	out := []Asked{}
	for _, r := range a.files.List(requestsDir) {
		id, err := person.Parse(strings.TrimSuffix(path.Base(r.Path), ".json"))
		if err != nil {
			continue
		}
		var x Asked
		if a.readJSON(r.Path, &x); x.ID == id.String() {
			out = append(out, x)
		}
	}
	return out
}

// answerAsk connects with who asked, or deletes the request.
func (a *App) answerAsk(id person.ID, yes bool) error {
	var x Asked
	a.readJSON(askFile(id), &x)
	if x.ID != id.String() {
		return errors.New("that request is gone")
	}
	if yes {
		who, c, list, err := cardMessage{x.Card, x.Statements}.check()
		if err != nil {
			return err
		}
		if who != id {
			return errors.New("that request is damaged")
		}
		if err := a.befriend(c, list); err != nil {
			return err
		}
	}
	if a.o.Notify != nil {
		a.o.Notify(Note{ID: "request " + x.ID, Gone: true})
	}
	return a.files.Remove(askFile(id), nil)
}
