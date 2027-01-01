package group

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/emersion/go-vcard"
	"golang.org/x/crypto/ssh"

	"personalsync/identity"
	"personalsync/people"
	"personalsync/person"
	"personalsync/profile"
)

// Once the user has an identity, only what its key signed decides which devices
// are the user's. The key is on the devices that the user picks. What other
// devices say in their own statements is then a request, which the user can
// confirm on one that has the key. So a stolen device cannot bring in others,
// or remove any.

const (
	keyFile = "identity_key" // a secret of the profile
	pinFile = "identity.json"
	// CardPath is the user's own contact.
	CardPath = "contacts/personal/me.vcf"
	// PersonField has a person's ID on a contact.
	PersonField = "X-PERSONALSYNC-ID"
	nameParam   = "X-NAME"
)

var (
	// ErrNoKey means that this has to be done on another device.
	ErrNoKey = errors.New("this device may not add or remove your devices; do it on one that may")
	errNone  = errors.New("you have no card yet")
)

type pin struct {
	Person person.ID `json:"person"`
}

// Person returns the user's identity. It is remembered on each device, so that
// another one cannot replace it through the synced files.
func (g *Group) Person() (person.ID, bool) {
	var p *pin
	if g.People == nil || g.Profile.Load(pinFile, &p) != nil || p == nil {
		return person.ID{}, false
	}
	return p.Person, true
}

func (g *Group) me() (people.Person, bool) {
	id, ok := g.Person()
	if !ok {
		return people.Person{}, false
	}
	return g.People.Get(id), true
}

// Me returns the user as a person.
func (g *Group) Me() (people.Person, bool) { return g.me() }

// Certified says whether this device has been confirmed as one of the user's.
func (g *Group) Certified() bool {
	me, ok := g.me()
	return ok && me.Has(g.Profile.ID)
}

// Claim is this device's own statement, to show to others. It is "" if it has none.
func (g *Group) Claim() string {
	me, ok := g.me()
	if !ok || !me.Has(g.Profile.ID) {
		return ""
	}
	return me.Statements[g.Profile.ID].String()
}

func (g *Group) key() (ed25519.PrivateKey, error) {
	b, err := g.Profile.ReadSecret(keyFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoKey
	}
	if err != nil {
		return nil, err
	}
	k, err := ssh.ParseRawPrivateKey(b)
	if err != nil {
		return nil, err
	}
	ek, ok := k.(*ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("the identity key is of a wrong kind")
	}
	if id, ok := g.Person(); !ok || person.Of(*ek) != id {
		return nil, ErrNoKey // of an identity that is no longer used
	}
	return *ek, nil
}

// HasKey says whether this device may add and remove the user's devices.
func (g *Group) HasKey() bool {
	_, err := g.key()
	return err == nil
}

// Key returns the identity key, to give it to another device or to print it.
func (g *Group) Key() (ed25519.PrivateKey, error) { return g.key() }

// Create gives the user an identity, with all current devices. name is what
// others see.
func (g *Group) Create(name string) error {
	if name = profile.CleanName(name); name == "" {
		return errors.New("empty name")
	}
	if g.People == nil {
		return errors.New("not possible here")
	}
	if _, ok := g.Person(); ok {
		return errors.New("you already have a card")
	}
	k, err := person.NewKey()
	if err != nil {
		return err
	}
	if err := g.take(k); err != nil {
		return err
	}
	peers, err := g.Profile.Peers()
	if err != nil {
		return err
	}
	for _, p := range append(peers, profile.Peer{ID: g.Profile.ID}) {
		if err := g.certify(p.ID, false); err != nil {
			return err
		}
	}
	if err := g.vouch(); err != nil { // for the names
		return err
	}
	if err := g.writeCard(name); err != nil {
		return err
	}
	g.changed()
	return nil
}

// take keeps a key and its identity.
func (g *Group) take(k ed25519.PrivateKey) error {
	block, err := profile.EncodeKey(k)
	if err != nil {
		return err
	}
	if err := g.Profile.WriteSecret(keyFile, block); err != nil {
		return err
	}
	if err := g.Profile.Save(pinFile, pin{person.Of(k)}); err != nil {
		return err
	}
	return g.tellHolds(true)
}

// Give accepts the identity key from another of the user's devices, or a printed
// one. It must be that of the identity in use, if there is one.
func (g *Group) Give(k ed25519.PrivateKey) error {
	if id, ok := g.Person(); ok && person.Of(k) != id {
		return errors.New("that is the key of somebody else, or of another card of yours")
	}
	if err := g.take(k); err != nil {
		return err
	}
	// This may be a new device, after all others were lost.
	if !g.Certified() {
		if err := errors.Join(g.certify(g.Profile.ID, false), g.vouch()); err != nil {
			return err
		}
	}
	g.changed()
	return nil
}

// Keeps says whether the key is here and stays. The answer counts for another
// device that deletes its own.
func (g *Group) Keeps() bool {
	g.holding.Lock()
	defer g.holding.Unlock()
	return !g.dropping && g.HasKey()
}

// Drop deletes the key here. Another device has to have it: keeps asks that one
// for its Keeps, as the files that say so may be old. Of devices that do this at
// the same time, the last one finds nobody who keeps it, and fails.
func (g *Group) Drop(keeps func(identity.ID) error) error {
	g.holding.Lock()
	busy := g.dropping
	g.dropping = true
	g.holding.Unlock()
	if busy {
		return errors.New("it is busy with the last change")
	}
	defer func() {
		g.holding.Lock()
		g.dropping = false
		g.holding.Unlock()
	}()
	err := errors.New("no other device could add or remove devices then; choose another one first")
	for _, d := range g.Holders() {
		if d == g.Profile.ID {
			continue
		}
		if err = keeps(d); err == nil {
			break
		}
	}
	if err != nil {
		return err
	}
	if err := g.Profile.RemoveSecret(keyFile); err != nil {
		return err
	}
	if err := g.tellHolds(false); err != nil {
		return err
	}
	g.changed()
	return nil
}

func (g *Group) holds(d identity.ID) string {
	id, _ := g.Person()
	return people.Path(id, "keys/"+strings.TrimSuffix(d.Onion(), ".onion"))
}

// tellHolds lets the user's other devices show where the key is. It decides
// nothing.
func (g *Group) tellHolds(yes bool) error {
	if !yes {
		if err := g.Files.Remove(g.holds(g.Profile.ID), nil); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	_, err := g.Files.Write(g.holds(g.Profile.ID), []byte("has the key\n"), nil)
	return err
}

// Holders are the devices that say they have the key.
func (g *Group) Holders() []identity.ID {
	me, ok := g.me()
	if !ok {
		return nil
	}
	return slices.DeleteFunc(me.Devices(), func(d identity.ID) bool {
		_, has := g.Files.Stat(g.holds(d))
		return !has
	})
}

// certify signs whether a device is the user's, if this one can.
func (g *Group) certify(d identity.ID, removed bool) error {
	me, ok := g.me()
	if !ok {
		return nil
	}
	k, err := g.key()
	if errors.Is(err, ErrNoKey) {
		return nil
	}
	if err != nil {
		return err
	}
	old, known := me.Statements[d]
	if known && old.Removed == removed || !known && removed {
		return nil
	}
	return g.People.Record(person.Sign(k, d, removed, now(Statement{Time: old.Time})))
}

// adopt takes over the identity that the user's other devices have, if this one
// has none and is part of it.
func (g *Group) adopt() error {
	if g.People == nil {
		return nil
	}
	if _, ok := g.Person(); ok {
		return nil
	}
	var best person.Statement
	for _, p := range g.People.All() {
		if s := p.Statements[g.Profile.ID]; p.Has(g.Profile.ID) && (best.Time.IsZero() || s.Time.Before(best.Time)) {
			best = s
		}
	}
	if best.Time.IsZero() {
		return nil
	}
	g.Log.Info("this device is now part of an identity", "person", best.Person)
	if err := g.Profile.Save(pinFile, pin{best.Person}); err != nil {
		return err
	}
	g.changed()
	return nil
}

// Other returns another identity that one of the user's devices belongs to. That
// is so when two devices got one separately, before they were paired.
func (g *Group) Other() (person.ID, bool) {
	me, ok := g.me()
	if !ok {
		return person.ID{}, false
	}
	peers, _ := g.Profile.Peers()
	var out []person.ID
	for id, p := range g.People.All() {
		if id != me.ID && slices.ContainsFunc(peers, func(q profile.Peer) bool { return p.Has(q.ID) }) {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return person.ID{}, false
	}
	slices.SortFunc(out, func(a, b person.ID) int { return bytes.Compare(a[:], b[:]) })
	return out[0], true
}

// Leave gives up this device's identity, so that it can be confirmed for that of
// the others.
func (g *Group) Leave() error {
	if _, ok := g.Other(); !ok {
		return errors.New("your other devices have no other card")
	}
	id, _ := g.Person()
	for _, r := range g.Files.List(people.Path(id, "")) {
		if err := g.Files.Remove(r.Path, nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	err := errors.Join(g.Profile.RemoveSecret(keyFile), g.Profile.RemoveSecret(pinFile))
	if err != nil {
		return err
	}
	if err := errors.Join(g.vouch(), g.Apply()); err != nil {
		return err
	}
	g.changed()
	return nil
}

// Request is what a device without the key would like to change.
type Request struct {
	Device identity.ID
	Name   string
	Remove bool
	By     identity.ID
}

// Requests are for the user to confirm on a device with the key.
func (g *Group) Requests() []Request {
	me, ok := g.me()
	if !ok || !g.HasKey() {
		return nil
	}
	var out []Request
	for d, s := range g.latest() {
		signed, known := me.Statements[d]
		switch {
		case d == g.Profile.ID, s.Removed == signed.Removed && known, s.Removed && !known:
		case known && !s.Time.After(signed.Time): // answered already
		default:
			out = append(out, Request{Device: d, Name: s.Name, Remove: s.Removed, By: s.By})
		}
	}
	slices.SortFunc(out, func(a, b Request) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), bytes.Compare(a.Device[:], b.Device[:]))
	})
	return out
}

// Answer confirms or refuses a request.
func (g *Group) Answer(d identity.ID, yes bool) error {
	i := slices.IndexFunc(g.Requests(), func(r Request) bool { return r.Device == d })
	if i < 0 {
		return errors.New("there is no such question")
	}
	r := g.Requests()[i]
	remove := r.Remove == yes // refused to add, or agreed to remove
	k, err := g.key()
	if err != nil {
		return err
	}
	me, _ := g.me()
	before := g.latest()[d]
	if t := me.Statements[d].Time; t.After(before.Time) {
		before.Time = t
	}
	if err := g.People.Record(person.Sign(k, d, remove, now(before))); err != nil {
		return err
	}
	return g.Apply()
}

// applyIdentity trusts the devices that the identity key says are the user's. One that was
// paired with this one stays until that is answered.
func (g *Group) applyIdentity(me people.Person) error {
	peers, err := g.Profile.Peers()
	if err != nil {
		return err
	}
	names := g.latest()
	any := false
	for d, s := range me.Statements {
		known := slices.ContainsFunc(peers, func(p profile.Peer) bool { return p.ID == d })
		if d == g.Profile.ID || known != s.Removed {
			continue
		}
		if s.Removed {
			err = g.Profile.Untrust(d)
			g.Log.Warn("device removed", "device", d.Fingerprint())
		} else {
			name := unique(names[d].Name, peers)
			err = g.Profile.Trust(profile.Peer{ID: d, Name: name})
			peers = append(peers, profile.Peer{ID: d, Name: name})
			g.Log.Info("device added", "name", name, "device", d.Fingerprint())
		}
		if err != nil && !errors.Is(err, profile.ErrTrusted) {
			return fmt.Errorf("%s: %w", d.Fingerprint(), err)
		}
		any = true
	}
	if any {
		g.changed()
	}
	return nil
}

// Order has the user's devices in the order in which others should try them.
func (g *Group) Order() []identity.ID {
	me, ok := g.me()
	if !ok {
		return nil
	}
	return Sorted(me, me.Link.Order)
}

// Sorted returns a person's devices: first those in order, then the others.
func Sorted(p people.Person, order []identity.ID) []identity.ID {
	all := p.Devices()
	place := func(d identity.ID) int {
		if i := slices.Index(order, d); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(all, func(a, b identity.ID) int { return cmp.Compare(place(a), place(b)) })
	return all
}

// SetOrder changes Order.
func (g *Group) SetOrder(order []identity.ID) error {
	id, ok := g.Person()
	if !ok {
		return errNone
	}
	if err := g.People.SetLink(id, func(l *people.Link) { l.Order = order }); err != nil {
		return err
	}
	return g.keepCard()
}

// fields are the parts of the user's card that follow from the statements.
func (g *Group) fields() []*vcard.Field {
	me, _ := g.me()
	names := g.latest()
	var out []*vcard.Field
	for i, d := range g.Order() {
		p := vcard.Params{"VALUE": {"text"}, vcard.ParamPreferred: {fmt.Sprint(min(i+1, 100))}}
		if n := plain(names[d].Name); n != "" {
			p[nameParam] = []string{n}
		}
		out = append(out, &vcard.Field{Value: me.Statements[d].String(), Params: p})
	}
	return out
}

// plain leaves out what has a meaning in a vCard.
func plain(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`;:,="\^`, r) || r < ' ' {
			return ' '
		}
		return r
	}, s))
}

func same(a, b []*vcard.Field) bool {
	return slices.EqualFunc(a, b, func(x, y *vcard.Field) bool {
		return x.Value == y.Value && x.Params.Get(vcard.ParamPreferred) == y.Params.Get(vcard.ParamPreferred) && x.Params.Get(nameParam) == y.Params.Get(nameParam)
	})
}

// Card returns the user's own contact.
func (g *Group) Card() (vcard.Card, error) {
	b, _, err := g.Files.Read(CardPath)
	if err != nil {
		return nil, err
	}
	return vcard.NewDecoder(bytes.NewReader(b)).Decode()
}

// keepCard puts right what follows from the statements, if another program has
// changed it or there is news. All devices write the same.
func (g *Group) keepCard() error {
	id, ok := g.Person()
	if !ok || !g.Certified() {
		return nil
	}
	c, err := g.Card()
	if errors.Is(err, fs.ErrNotExist) {
		if _, known := g.Files.Stat(people.Path(id, "name")); !known {
			return nil // it has not arrived yet
		}
		b, _, err := g.Files.Read(people.Path(id, "name"))
		if err != nil {
			return err
		}
		return g.writeCard(strings.TrimSpace(string(b)))
	}
	if err != nil {
		return err
	}
	name := profile.CleanName(c.PreferredValue(vcard.FieldFormattedName))
	want := g.fields()
	if c.Value(PersonField) == id.String() && same(c[vcard.FieldKey], want) && name != "" {
		return g.remember(id, name)
	}
	if name == "" {
		name = "Me"
		c.SetValue(vcard.FieldFormattedName, name)
	}
	c.SetValue(PersonField, id.String())
	c[vcard.FieldKey] = want
	return errors.Join(g.putCard(c), g.remember(id, name))
}

// remember keeps the name for when somebody deletes the card.
func (g *Group) remember(id person.ID, name string) error {
	_, err := g.Files.Write(people.Path(id, "name"), []byte(name+"\n"), nil)
	return err
}

func (g *Group) writeCard(name string) error {
	id, ok := g.Person()
	if !ok {
		return errNone
	}
	c, err := g.Card()
	if errors.Is(err, fs.ErrNotExist) {
		c, err = vcard.Card{}, nil
		c.SetValue(vcard.FieldVersion, "4.0")
		c.SetValue(vcard.FieldUID, "me-"+id.String()[:16])
	}
	if err != nil {
		return err
	}
	c.SetValue(vcard.FieldFormattedName, name)
	c.SetValue(PersonField, id.String())
	c[vcard.FieldKey] = g.fields()
	return errors.Join(g.putCard(c), g.remember(id, name))
}

// Rename changes the name that others see.
func (g *Group) Rename(name string) error {
	if name = profile.CleanName(name); name == "" {
		return errors.New("empty name")
	}
	return g.writeCard(name)
}

func (g *Group) putCard(c vcard.Card) error {
	var b bytes.Buffer
	if err := vcard.NewEncoder(&b).Encode(c); err != nil {
		return err
	}
	_, err := g.Files.Write(CardPath, b.Bytes(), nil)
	return err
}
