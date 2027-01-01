package app

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-vcard"

	"personalsync/group"
	"personalsync/identity"
	"personalsync/lan"
	"personalsync/link"
	"personalsync/pairing"
	"personalsync/people"
	"personalsync/person"
	"personalsync/profile"
)

// Other people. Their devices may connect if the user has their card and has
// ticked that, and then use nothing but link.Node.FriendServices.

const (
	cardService = "card@personalsync.v1"
	keyService  = "identity-key@personalsync.v1"
	mostCard    = 200 << 10 // bytes; a small picture fits
	lastCard    = "card.vcf"
	publicFile  = "public.json"
)

var errNoCard = errors.New("make your own card first, under People")

// fieldsToShare are those that the user can choose to show to others.
var fieldsToShare = []string{
	vcard.FieldPhoto, vcard.FieldNickname, vcard.FieldTelephone, vcard.FieldEmail, vcard.FieldAddress, vcard.FieldBirthday, vcard.FieldURL, vcard.FieldOrganization, vcard.FieldNote,
}

// cardMessage tells who somebody is. Card is a vCard, and Statements says which
// devices are theirs, or no longer.
type cardMessage struct {
	Card       string   `json:"card"`
	Statements []string `json:"statements"`
}

// keyMessage gives the identity key to another of the user's devices, or asks it
// to delete that.
type keyMessage struct {
	Key  string `json:"key,omitempty"`
	Drop bool   `json:"drop,omitempty"`
	Keep bool   `json:"keep,omitempty"` // asks whether it is there and stays
}

// PersonDevice is a device of a person.
type PersonDevice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	HasKey bool   `json:"hasKey"` // it may add and remove devices; only for the user's own
	Linked bool   `json:"linked"`
}

// Me is the user, as others see them.
type Me struct {
	ID        string         `json:"id"` // "" without a card
	Name      string         `json:"name"`
	HasKey    bool           `json:"hasKey"`    // this device may add and remove devices
	Confirmed bool           `json:"confirmed"` // this device is one of the user's
	Devices   []PersonDevice `json:"devices"`   // in the order in which others try them
	Requests  []KeyRequest   `json:"requests"`  // to answer on this device
	Other     bool           `json:"other"`     // another device has another card
	Fields    []string       `json:"fields"`    // what else others see
	Tells     bool           `json:"tells"`     // signed mail says whose it is
	Learns    bool           `json:"learns"`    // who writes is remembered from signed mail
}

// KeyRequest is a question whether to add or remove a device.
type KeyRequest struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Remove bool   `json:"remove"`
	By     string `json:"by"`
}

// Friend is somebody in the address book.
type Friend struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Trusted      bool              `json:"trusted"` // the user wants to be connected
	Met          bool              `json:"met"`     // so does the other one, as they were connected before
	Linked       bool              `json:"linked"`
	Devices      []PersonDevice    `json:"devices"` // in the order in which they are tried
	Unread       int               `json:"unread"`
	Ignored      bool              `json:"ignored"`
	Gives        map[string]string `json:"gives"`   // the user's calendars and address books, with how they are shared
	Through      []GroupGift       `json:"through"` // what they get as a member of groups
	Gets         []Got             `json:"gets"`
	Mail         string            `json:"mail"` // the rule for mail to them
	Emails       []Email           `json:"emails"`
	MayAskScreen bool              `json:"mayAskScreen"`   // to see this one
	Last         *TalkMessage      `json:"last,omitempty"` // the newest one of the conversation
}

// startPeople sets up what friends may do. Nothing is added to what they may use
// without a place here.
func (a *App) startPeople() {
	a.node.Friend = func(d identity.ID) bool { _, ok := a.friendOf(d); return ok }
	a.node.Vouched = a.vouched
	a.node.Claim = func(identity.ID) string { return a.group.Claim() }
	a.node.OnFriend = a.onFriend
	a.node.FriendServices = map[string]link.Handler{
		cardService:    a.receiveCard,
		talkService:    a.receiveTalk,
		mailService:    a.receiveMail,
		askService:     a.receiveAsk,
		lendService:    a.lend,
		screenService:  a.receiveScreen,  // asks the user each time, if they allow that
		directService:  a.receiveDirect,  // the same
		soundService:   a.receiveSound,   // only while they see the screen, and the user agrees
		controlService: a.receiveControl, // only while they see the screen, and the user agrees
		lan.Name:       a.node.Services[lan.Name],
	}
	a.node.Services[keyService] = told(a.receiveKey)
	a.node.Services[askService] = a.receiveAsk // own devices pass requests on to each other
}

// trustedPerson says whether to connect to somebody. That needs their card: a
// contact that was deleted is no friend.
func (a *App) trustedPerson(id person.ID) (people.Person, bool) {
	p := a.persons.Get(id)
	if me, ok := a.group.Person(); !p.Link.Trusted || ok && me == id {
		return p, false
	}
	_, ok := a.contacts()[id]
	return p, ok
}

// friendOf finds the friend whose device it is.
func (a *App) friendOf(d identity.ID) (person.ID, bool) {
	if d == a.Profile.ID || a.Profile.Trusted(d) {
		return person.ID{}, false
	}
	var found []person.ID
	for id, p := range a.persons.All() {
		if p.Has(d) {
			if _, ok := a.trustedPerson(id); ok {
				found = append(found, id)
			}
		}
	}
	if len(found) != 1 {
		return person.ID{}, false // none, or two people claim it
	}
	return found[0], true
}

// vouched lets in a new device of a friend that shows a statement by them.
func (a *App) vouched(d identity.ID, claim string) bool {
	s, err := person.ParseStatement(claim)
	if err != nil || s.Device != d || s.Removed {
		return false
	}
	if _, ok := a.trustedPerson(s.Person); !ok {
		return false
	}
	return a.record(s) == nil
}

// record keeps a friend's statement about a device, unless it is one of the
// user's own.
func (a *App) record(s person.Statement) error {
	if s.Device == a.Profile.ID || a.Profile.Trusted(s.Device) {
		return errors.New("somebody else says that one of your devices is theirs")
	}
	for id, p := range a.persons.All() {
		if id != s.Person && !s.Removed && p.Has(s.Device) {
			return fmt.Errorf("that device already belongs to %s", a.personName(id))
		}
	}
	return a.persons.Record(s)
}

func (a *App) personName(id person.ID) string {
	if c, ok := a.contacts()[id]; ok && c.name != "" {
		return c.name
	}
	return "unknown person " + id.String()[:8]
}

// closeOld ends links that are no longer allowed.
func (a *App) closeOld() {
	for _, l := range append(a.node.Links(), a.node.Friends()...) {
		if !a.node.Holds(l) {
			l.Close()
		}
	}
}

func (a *App) onFriend(l *link.Link) {
	a.changed()
	a.wg.Go(func() {
		select {
		case <-l.Done():
			a.changed()
			select {
			case a.friendGone <- struct{}{}:
			default:
			}
		case <-a.ctx.Done():
		}
	})
	a.wg.Go(func() { a.sendCard(l) })
	a.deliver(l)
	a.bringMail(l)
	a.pullNews(l.Peer)
	a.passOn(nil)
	a.fetchShared(l.Peer)
	a.keepLAN(l)
}

// friendLinks returns the devices of a person that there is a link to.
func (a *App) friendLinks(p people.Person) map[identity.ID]bool {
	out := map[identity.ID]bool{}
	for _, l := range a.node.Friends() {
		if p.Has(l.Peer) {
			out[l.Peer] = true
		}
	}
	return out
}

// keepFriends has one link to each friend, if possible. Their own devices pass on
// what comes through it.
func (a *App) keepFriends(ctx context.Context, t link.Transport) {
	const first, most = 5 * time.Second, 5 * time.Minute
	type try struct {
		busy bool
		next time.Time
		wait time.Duration
		has  int
		held bool // there was a link
	}
	done := make(chan person.ID)
	tries := map[person.ID]*try{}
	// It only wakes when there is something to do, for the battery of a phone.
	const longest = time.Minute
	tick := time.NewTimer(longest)
	defer tick.Stop()
	n := 0
	defer func() {
		for ; n > 0; n-- {
			<-done
		}
	}()
	for {
		changed, woken, now, until := a.files.Changed(), a.wakes(), time.Now(), longest
		for id := range a.persons.All() {
			p, ok := a.trustedPerson(id)
			if !ok {
				continue
			}
			x := tries[id]
			if x == nil {
				x = &try{wait: first}
				tries[id] = x
			}
			devices := len(p.Devices())
			if len(a.friendLinks(p)) > 0 {
				x.wait, x.held = first, true
				continue
			}
			if x.held {
				x.held, x.next = false, now.Add(first)
			}
			if x.has != devices {
				x.has, x.wait, x.next = devices, first, time.Time{} // there is a new one to try
			}
			if x.busy || devices == 0 || !a.group.Certified() {
				continue
			}
			if d := x.next.Sub(now); d > 0 {
				until = min(until, d)
				continue
			}
			x.busy = true
			n++
			go func() { a.reach(ctx, t, p); done <- id }()
		}
		tick.Reset(until)
		select {
		case <-ctx.Done():
			return
		case <-changed: // perhaps somebody is new; not for each of many files
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		case <-a.friendGone:
		case <-woken:
			for _, x := range tries {
				x.wait, x.next = first, time.Time{}
			}
		case id := <-done:
			n--
			x := tries[id]
			x.busy, x.next = false, time.Now().Add(x.wait+rand.N(x.wait/2))
			x.wait = min(x.wait*2, most)
		case <-tick.C:
		}
	}
}

// nextDevice is when to try another device of a friend, while Tor is still looking
// for the one before. That can take over a minute if it is switched off.
const nextDevice = 8 * time.Second

// reach tries a friend's devices until one answers.
func (a *App) reach(ctx context.Context, t link.Transport, p people.Person) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout+time.Minute)
	defer cancel()
	list := a.friendOrder(p)
	results := make(chan error)
	running := 0
	defer func() {
		cancel()
		for ; running > 0; running-- {
			<-results
		}
	}()
	for i := 0; i < len(list) || running > 0; {
		if i < len(list) {
			if len(a.friendLinks(p)) > 0 {
				return
			}
			d := list[i]
			i++
			running++
			go func() {
				dctx, stop := context.WithTimeout(ctx, connectTimeout)
				defer stop()
				_, err := a.node.Connect(dctx, t, d)
				if errors.Is(err, link.ErrDuplicate) {
					err = nil
				}
				if err != nil && ctx.Err() == nil {
					a.log.Info("a friend's device is not reachable", "friend", a.personName(p.ID), "device", d.Fingerprint(), "err", err)
				}
				results <- err
			}()
		}
		var next <-chan time.Time
		if i < len(list) {
			next = time.After(nextDevice)
		}
		select {
		case err := <-results:
			running--
			if err == nil {
				return
			}
		case <-next:
		case <-ctx.Done():
			return
		}
	}
}

// friendOrder is the user's order, and then that on the card.
func (a *App) friendOrder(p people.Person) []identity.ID {
	order := slices.Clone(p.Link.Order)
	for _, f := range a.contacts()[p.ID].keys {
		if s, err := person.ParseStatement(f.Value); err == nil && !slices.Contains(order, s.Device) {
			order = append(order, s.Device)
		}
	}
	return group.Sorted(p, order)
}

// publicFields are what the user shows besides the name.
func (a *App) publicFields() []string {
	id, _ := a.group.Person()
	out := []string{}
	if b, _, err := a.files.Read(people.Path(id, publicFile)); err == nil {
		json.Unmarshal(b, &out)
	}
	return slices.DeleteFunc(out, func(f string) bool { return !slices.Contains(fieldsToShare, f) })
}

func (a *App) setPublic(fields []string) error {
	id, ok := a.group.Person()
	if !ok {
		return errNoCard
	}
	for _, f := range fields {
		if !slices.Contains(fieldsToShare, f) {
			return fmt.Errorf("%q cannot be chosen", f)
		}
	}
	b, err := json.Marshal(append([]string{}, fields...))
	if err != nil {
		return err
	}
	_, err = a.files.Write(people.Path(id, publicFile), b, nil)
	return err
}

// myCard is what others get.
func (a *App) myCard(picture bool) (cardMessage, error) {
	me, ok := a.group.Me()
	if !ok || !a.group.Certified() {
		return cardMessage{}, errNoCard
	}
	all, err := a.group.Card()
	if errors.Is(err, fs.ErrNotExist) {
		return cardMessage{}, errNoCard
	}
	if err != nil {
		return cardMessage{}, err
	}
	c := vcard.Card{}
	c.SetValue(vcard.FieldVersion, "4.0")
	c.SetValue(vcard.FieldFormattedName, all.PreferredValue(vcard.FieldFormattedName))
	c.SetValue(group.PersonField, me.ID.String())
	c[vcard.FieldKey] = all[vcard.FieldKey]
	for _, f := range a.publicFields() {
		if l := all[f]; len(l) > 0 && (picture || f != vcard.FieldPhoto) {
			c[f] = l
		}
	}
	m := cardMessage{}
	for _, s := range me.Statements {
		m.Statements = append(m.Statements, s.String())
	}
	slices.Sort(m.Statements)
	m.Card, err = encodeCard(c)
	if err == nil && len(m.Card) > mostCard-20<<10 && picture {
		return a.myCard(false)
	}
	return m, err
}

func encodeCard(c vcard.Card) (string, error) {
	var b bytes.Buffer
	err := vcard.NewEncoder(&b).Encode(c)
	return b.String(), err
}

// check returns whose card it is, if the statements are right.
func (m cardMessage) check() (id person.ID, c vcard.Card, list []person.Statement, err error) {
	c, err = vcard.NewDecoder(strings.NewReader(m.Card)).Decode()
	if err != nil {
		return id, nil, nil, errors.New("the card cannot be read")
	}
	if id, err = person.Parse(c.Value(group.PersonField)); err != nil {
		return id, nil, nil, errors.New("the card does not say whose it is")
	}
	for _, f := range c[vcard.FieldKey] {
		m.Statements = append(m.Statements, f.Value)
	}
	for _, text := range m.Statements {
		s, err := person.ParseStatement(text)
		if err != nil || s.Person != id {
			return id, nil, nil, errors.New("the card has a statement by somebody else, or a damaged one")
		}
		list = append(list, s)
	}
	return id, c, list, nil
}

// belongs says whether a device is among those of the statements.
func belongs(d identity.ID, list []person.Statement) bool {
	var last person.Statement
	for _, s := range list {
		if s.Device == d && (last.Time.IsZero() || s.Newer(last)) {
			last = s
		}
	}
	return !last.Time.IsZero() && !last.Removed
}

// keepCard puts a card into the address book, or updates it. What the user has
// changed there stays.
func (a *App) keepCard(id person.ID, c vcard.Card) error {
	name := clean(c.PreferredValue(vcard.FieldFormattedName), 100, false)
	if name == "" {
		return errors.New("the card has no name")
	}
	c.SetValue(vcard.FieldFormattedName, name)
	onlyOwnPictures(c)
	before := vcard.Card{}
	if b, _, err := a.files.Read(people.Path(id, lastCard)); err == nil {
		before, _ = vcard.NewDecoder(bytes.NewReader(b)).Decode()
	}
	where, now := "contacts/personal/"+id.String()[:20]+".vcf", vcard.Card(nil)
	if old, ok := a.contacts()[id]; ok {
		b, _, err := a.files.Read(old.path)
		if err != nil {
			return err
		}
		if now, err = vcard.NewDecoder(bytes.NewReader(b)).Decode(); err != nil {
			return err
		}
		where = old.path
	}
	if now == nil {
		now = vcard.Card{}
		now.SetValue(vcard.FieldVersion, "4.0")
		now.SetValue(vcard.FieldUID, "person-"+id.String()[:20])
		now.SetValue(group.PersonField, id.String())
		before = vcard.Card{}
	}
	had := emails(now)
	values := func(c vcard.Card, f string) (out []string) {
		for _, x := range c[f] {
			out = append(out, x.Value)
		}
		return out
	}
	for _, f := range append([]string{vcard.FieldFormattedName}, fieldsToShare...) {
		if slices.Equal(values(now, f), values(before, f)) { // the user has not changed it
			if now[f] = c[f]; len(c[f]) == 0 {
				delete(now, f)
			}
		}
	}
	now[vcard.FieldKey] = c[vcard.FieldKey]
	text, err := encodeCard(now)
	if err != nil {
		return err
	}
	if err := a.claimMail(id, emails(c), had); err != nil { // before the contact has them
		return err
	}
	if _, err := a.files.Write(where, []byte(text), nil); err != nil {
		return err
	}
	if text, err = encodeCard(c); err != nil {
		return err
	}
	_, err = a.files.Write(people.Path(id, lastCard), []byte(text), nil)
	return err
}

// sendCard tells a friend's device who this is, over a link.
func (a *App) sendCard(l *link.Link) {
	m, err := a.myCard(true)
	if err != nil {
		return
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	ch, err := l.Open(cardService, nil)
	if err != nil {
		return
	}
	defer ch.Close()
	defer time.AfterFunc(2*time.Minute, func() { ch.Close() }).Stop()
	if _, err := ch.Write(b); err != nil {
		return
	}
	ch.CloseWrite()
	if s, _ := readAll(ch, 500); s != "ok" {
		a.log.Info("a friend did not take the card", "reason", clean(s, 200, false))
	}
}

func (a *App) receiveCard(l *link.Link, ch link.Channel, _ []byte) {
	defer time.AfterFunc(2*time.Minute, func() { ch.Close() }).Stop()
	text, err := readAll(ch, 2*mostCard)
	var m cardMessage
	if err == nil {
		err = json.Unmarshal([]byte(text), &m)
	}
	if err != nil {
		fmt.Fprint(ch, "not understood")
		return
	}
	if err := a.takeCard(l.Peer, m); err != nil {
		a.log.Info("card of a friend not taken", "err", err)
		fmt.Fprint(ch, clean(err.Error(), 200, false))
		return
	}
	fmt.Fprint(ch, "ok")
}

func (a *App) takeCard(from identity.ID, m cardMessage) error {
	who, ok := a.friendOf(from)
	id, c, list, err := m.check()
	if err != nil {
		return err
	}
	if !ok || id != who || !belongs(from, list) {
		return errors.New("that is not the card of who sent it")
	}
	a.mu.Lock()
	wait := max(0, time.Until(a.cardTime[id].Add(time.Second)))
	if wait < 5*time.Second {
		a.cardTime[id] = time.Now().Add(wait)
	}
	a.mu.Unlock()
	if wait >= 5*time.Second || !sleep(a.ctx, wait) {
		return errors.New("too often")
	}
	for _, s := range list {
		if err := a.record(s); err != nil {
			a.log.Warn("statement not taken", "of", a.personName(id), "err", err)
		}
	}
	if !a.persons.Get(id).Link.Met {
		if err := a.persons.SetLink(id, func(l *people.Link) { l.Met = true }); err != nil {
			return err
		}
	}
	return a.keepCard(id, c)
}

// tellFriends sends the card again if it was changed, by whatever program or
// device. They also learn of a lost device in this way.
func (a *App) tellFriends() {
	m, err := a.myCard(true)
	if err != nil {
		return
	}
	b, _ := json.Marshal(m)
	now := sha256.Sum256(b)
	a.mu.Lock()
	same := a.cardSent == now
	a.cardSent = now
	a.mu.Unlock()
	if same {
		return
	}
	a.soon("card", func() {
		for _, l := range a.node.Friends() {
			a.sendCard(l)
		}
	})
}

// friendSide is for connecting with another person by a code.
func (a *App) friendSide(id int, peer identity.ID, secret [16]byte) (*pairing.Side, error) {
	mine, err := a.myCard(false)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(mine)
	if err != nil {
		return nil, err
	}
	c, err := a.group.Card()
	if err != nil {
		return nil, err
	}
	ask := a.askPair(id, true)
	return &pairing.Side{
		Self: a.Profile.ID, Peer: peer, Secret: secret, Friend: true,
		Me: pairing.Info{Name: profile.CleanName(c.PreferredValue(vcard.FieldFormattedName)), Card: b},
		Merge: func(ctx context.Context, them pairing.Info) bool {
			if _, _, err := friendCard(peer, them); err != nil {
				a.log.Warn("not connected with a person", "err", err)
				return false
			}
			return ask(ctx, them)
		},
		Trust: func(them pairing.Info) error {
			c, list, err := friendCard(peer, them)
			if err != nil {
				return err
			}
			if me, _ := a.group.Person(); list[0].Person == me {
				return errors.New("that is your own card")
			}
			return a.befriend(c, list)
		},
	}, nil
}

// friendCard checks what came with a code: the device has to be of the person
// whose name the user was shown.
func friendCard(peer identity.ID, them pairing.Info) (vcard.Card, []person.Statement, error) {
	var m cardMessage
	if json.Unmarshal(them.Card, &m) != nil {
		return nil, nil, errors.New("the other person sent no card")
	}
	_, c, list, err := m.check()
	if err != nil {
		return nil, nil, err
	}
	if !belongs(peer, list) {
		return nil, nil, errors.New("the other device is not of the person on the card")
	}
	if profile.CleanName(c.PreferredValue(vcard.FieldFormattedName)) != them.Name {
		return nil, nil, errors.New("the name on the card is another one")
	}
	return c, list, nil
}

// befriend keeps a card and trusts the person.
func (a *App) befriend(c vcard.Card, list []person.Statement) error {
	id := list[0].Person
	if err := a.keepCard(id, c); err != nil {
		return err
	}
	for _, s := range list {
		if err := a.record(s); err != nil {
			return err
		}
	}
	return a.trust(id, true)
}

// trust ticks "connect directly" for somebody in the address book, or takes that back.
func (a *App) trust(id person.ID, yes bool) error {
	c, ok := a.contacts()[id]
	me, has := a.group.Person()
	switch {
	case !ok:
		return errors.New("that person is not in the address book")
	case yes && !has:
		return errNoCard
	case has && me == id:
		return errors.New("that is you")
	}
	if yes {
		for _, f := range c.keys {
			if s, err := person.ParseStatement(f.Value); err == nil && s.Person == id {
				if err := a.record(s); err != nil {
					return err
				}
			}
		}
	}
	err := a.persons.SetLink(id, func(l *people.Link) { l.Trusted = yes })
	if !yes {
		err = errors.Join(err, a.stopSharing(id))
	}
	a.closeOld()
	a.changed()
	return err
}

func (a *App) addCard(text string) (string, error) {
	if len(text) > mostCard {
		return "", errors.New("that is too large for a card")
	}
	id, c, _, err := cardMessage{Card: text}.check()
	if err != nil {
		return "", err
	}
	if me, ok := a.group.Person(); ok && me == id {
		return "", errors.New("that is your own card")
	}
	return id.String(), a.keepCard(id, c)
}

// myself is for State.
func (a *App) myself() Me {
	m := Me{Devices: []PersonDevice{}, Requests: []KeyRequest{}, Fields: []string{}}
	me, ok := a.group.Me()
	if !ok {
		return m
	}
	m.ID, m.HasKey, m.Confirmed = me.ID.String(), a.group.HasKey(), a.group.Certified()
	_, m.Other = a.group.Other()
	x := a.mailFile(me.ID)
	m.Tells, m.Learns = !x.Silent, !x.Deaf
	m.Name, m.Fields = a.contacts()[me.ID].name, a.publicFields()
	holders, linked := a.group.Holders(), a.linkedNow()
	for _, d := range a.group.Order() {
		x := PersonDevice{ID: d.Onion(), Name: DeviceName(a.Profile, d), HasKey: slices.Contains(holders, d), Linked: linked[d]}
		if d == a.Profile.ID {
			x.Name, x.Linked = a.Profile.Name(), true
		}
		m.Devices = append(m.Devices, x)
	}
	for _, r := range a.group.Requests() {
		m.Requests = append(m.Requests, KeyRequest{ID: r.Device.Onion(), Name: r.Name, Remove: r.Remove, By: DeviceName(a.Profile, r.By)})
	}
	return m
}

// friends is for State.
func (a *App) friends() []Friend {
	out := []Friend{}
	me, _ := a.group.Person()
	for id, c := range a.contacts() {
		if id == me {
			continue
		}
		p, trusted := a.trustedPerson(id)
		links := a.friendLinks(p)
		f := Friend{ID: id.String(), Name: cmp.Or(c.name, id.String()[:8]), Trusted: trusted, Ignored: p.Link.Ignored, Met: p.Link.Met || len(links) > 0, Linked: len(links) > 0, Devices: []PersonDevice{}}
		names := map[identity.ID]string{}
		for _, k := range c.keys {
			if s, err := person.ParseStatement(k.Value); err == nil && s.Person == id {
				names[s.Device] = clean(k.Params.Get("X-NAME"), 40, false)
			}
		}
		for _, d := range a.friendOrder(p) {
			f.Devices = append(f.Devices, PersonDevice{ID: d.Onion(), Name: names[d], Linked: links[d]})
		}
		f.Unread, f.Last = a.talkState(id)
		f.Gives, _ = a.givenTo(id)
		f.Through, _ = a.throughGroups(id)
		f.Gets = a.got(id)
		f.Mail, f.Emails = a.mailOf(id)
		out = append(out, f)
	}
	slices.SortFunc(out, func(x, y Friend) int {
		return cmp.Or(cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), cmp.Compare(x.ID, y.ID))
	})
	return out
}

// moveKey gives the identity key to another device, or takes it back.
func (a *App) moveKey(device string, yes bool) error {
	d, err := identity.ParseOnion(device)
	if err != nil {
		return err
	}
	if d == a.Profile.ID {
		if yes {
			return errors.New("do that on a device that has it already")
		}
		return a.dropKey()
	}
	if err := a.trusted(device); err != nil {
		return err
	}
	k, err := a.group.Key()
	if err != nil {
		return err
	}
	if me, _ := a.group.Me(); !me.Has(d) {
		return errors.New("that device has not been confirmed as yours")
	}
	m := keyMessage{Drop: !yes}
	if yes {
		m.Key = person.Code(k)
	}
	return a.named(d, a.tell(d, keyService, m))
}

func (a *App) dropKey() error {
	return a.group.Drop(func(d identity.ID) error { return a.named(d, a.tell(d, keyService, keyMessage{Keep: true})) })
}

func (a *App) receiveKey(from identity.ID, m keyMessage) error {
	if me, ok := a.group.Me(); !ok || !me.Has(from) {
		return errors.New("not allowed")
	}
	if m.Keep {
		if !a.group.Keeps() {
			return errors.New("no other device could add or remove devices then; choose another one first")
		}
		return nil
	}
	if m.Drop {
		return a.dropKey()
	}
	k, err := person.ParseCode(m.Key)
	if err != nil {
		return err
	}
	if _, ok := a.group.Person(); !ok {
		return errors.New("not ready yet, try again")
	}
	return a.group.Give(k)
}

func devicesOf(list []string) ([]identity.ID, error) {
	var out []identity.ID
	for _, s := range list {
		d, err := identity.ParseOnion(s)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func about(f func(a *App, id person.ID, r Request) error) func(*App, Request) (any, error) {
	return func(a *App, r Request) (any, error) {
		id, err := person.Parse(r.ID)
		if err != nil {
			return nil, err
		}
		return nil, f(a, id, r)
	}
}

func does(f func(a *App, r Request) error) func(*App, Request) (any, error) {
	return func(a *App, r Request) (any, error) {
		err := f(a, r)
		a.changed()
		return nil, err
	}
}

// personRequests are the part of Call that is about people.
var personRequests map[string]func(*App, Request) (any, error)

func init() {
	personRequests = map[string]func(*App, Request) (any, error){
		"me.create": does(func(a *App, r Request) error { return a.group.Create(r.Name) }),
		"me.rename": does(func(a *App, r Request) error {
			return a.group.Rename(r.Name)
		}),
		"me.fields": does(func(a *App, r Request) error { return a.setPublic(r.List) }),
		"me.order": does(func(a *App, r Request) error {
			l, err := devicesOf(r.List)
			if err != nil {
				return err
			}
			return a.group.SetOrder(l)
		}),
		"me.answer": does(func(a *App, r Request) error {
			d, err := identity.ParseOnion(r.ID)
			if err != nil {
				return err
			}
			return a.group.Answer(d, r.Yes)
		}),
		"me.key":   does(func(a *App, r Request) error { return a.moveKey(r.ID, r.Yes) }),
		"me.leave": does(func(a *App, r Request) error { return a.group.Leave() }),
		"me.restore": does(func(a *App, r Request) error {
			k, err := person.ParseCode(r.Code)
			if err != nil {
				return err
			}
			return a.group.Give(k)
		}),
		"me.backup": func(a *App, r Request) (any, error) {
			k, err := a.group.Key()
			if err != nil {
				return nil, err
			}
			return map[string]string{"code": person.Code(k)}, nil
		},
		"me.card": func(a *App, r Request) (any, error) {
			m, err := a.myCard(true)
			return map[string]string{"text": m.Card}, err
		},
		"person.add": func(a *App, r Request) (any, error) {
			id, err := a.addCard(r.Text)
			return map[string]string{"id": id}, err
		},
		"talk": func(a *App, r Request) (any, error) {
			id, err := person.Parse(r.ID)
			if err != nil {
				return nil, err
			}
			return a.messages(id), nil
		},
		"talk.say": about(func(a *App, id person.ID, r Request) error {
			files, err := a.attach(r.Files)
			if err != nil {
				return err
			}
			return a.say(id, r.Text, r.Key, files)
		}),
		"talk.contact": about(func(a *App, id person.ID, r Request) error { return a.sayCard(id, r.Key) }),
		"talk.keep":    about(func(a *App, id person.ID, r Request) error { return a.keepContact(id, r.Key) }),
		"contacts":     func(a *App, r Request) (any, error) { return a.findCards(r.Text), nil },
		"talk.delete":  about(func(a *App, id person.ID, r Request) error { return a.unsay(id, r.Key) }),
		"talk.read":    about(func(a *App, id person.ID, r Request) error { return a.haveRead(id) }),
		"person.ignore": about(func(a *App, id person.ID, r Request) error {
			err := a.persons.SetLink(id, func(x *people.Link) { x.Ignored = r.Yes })
			a.changed()
			return err
		}),
		"person.ask":    does(func(a *App, r Request) error { return a.askToConnect(r.ID, r.Key, r.Text) }), // who wrote a post
		"person.answer": about(func(a *App, id person.ID, r Request) error { return a.answerAsk(id, r.Yes) }),
		"person.share":  about(func(a *App, id person.ID, r Request) error { return a.give(id, r.Folder, r.Kind) }),
		"person.show":   about(func(a *App, id person.ID, r Request) error { return a.wantBorrowed(id, r.Key, r.Yes) }),
		"person.mail":   about(func(a *App, id person.ID, r Request) error { return a.setMailRule(id, r.Kind) }),
		"person.email":  about(func(a *App, id person.ID, r Request) error { return a.confirmMail(id, r.Key, r.Yes) }),
		"person.screen": about(func(a *App, id person.ID, r Request) error { return a.allowScreenAsk(id, r.Yes) }),
		"person.meet":   about(func(a *App, id person.ID, r Request) error { return a.meet(id, r.Key, r.Yes) }),
		"me.mail":       does(func(a *App, r Request) error { return a.setMailChoice(r.Kind, r.Yes) }),
		"person.trust":  about(func(a *App, id person.ID, r Request) error { return a.trust(id, r.Yes) }),
		"person.order": about(func(a *App, id person.ID, r Request) error {
			l, err := devicesOf(r.List)
			if err != nil {
				return err
			}
			return a.persons.SetLink(id, func(x *people.Link) { x.Order = l })
		}),
	}
}
