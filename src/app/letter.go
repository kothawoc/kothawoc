package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	netmail "net/mail"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-vcard"

	"personalsync/group"
	"personalsync/identity"
	"personalsync/link"
	"personalsync/mail"
	"personalsync/mail/send"
	"personalsync/mail/sign"
	"personalsync/people"
	"personalsync/person"
)

// Mail that goes straight to a friend's device, and what signed mail tells about
// who writes.

const (
	mailService = "mail@personalsync.v1"
	mailRules   = "mail.json"
	// A friend may leave this much in a day.
	mostMailBytes = 500 << 20
	mostMails     = 2000

	arrivedMail = mail.Root + "/arrived" // which signed messages came through a provider
	writersDir  = mail.Root + "/writers"
	mostWriters = 2000
	later       = "later: " // begins a refusal that is not for good
)

// mailFile holds the user's choices about mail with a person.
type mailFile struct {
	Rule string `json:"rule,omitempty"` // see send
	// Claimed are addresses in the contact that did not come from the user, and
	// Confirmed those of them that the user says are right. Anybody can write any
	// address on their card, and would otherwise get the mail for it.
	Claimed   []string `json:"claimed,omitempty"`
	Confirmed []string `json:"confirmed,omitempty"`
	// In the user's own: signed mail does not say who they are, and nothing is
	// learnt from that of others.
	Silent bool `json:"silent,omitempty"`
	Deaf   bool `json:"deaf,omitempty"`
}

// Email is an address of a friend.
type Email struct {
	Address   string `json:"address"`
	Confirmed bool   `json:"confirmed"` // mail for it may go to their devices
	Claimed   bool   `json:"claimed"`   // it came from them, not from the user
	Shared    bool   `json:"shared"`    // somebody else has it too, so nobody gets it directly
}

func plainAddress(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.TrimSpace(strings.TrimPrefix(s, "mailto:"))
}

func emails(c vcard.Card) (out []string) {
	for _, f := range c[vcard.FieldEmail] {
		if m := plainAddress(f.Value); strings.Contains(m, "@") && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

func (a *App) mailFile(id person.ID) (x mailFile) {
	if b, _, err := a.files.Read(people.Path(id, mailRules)); err == nil {
		json.Unmarshal(b, &x)
	}
	return x
}

func (a *App) changeMail(id person.ID, f func(*mailFile)) error {
	a.mailMu.Lock()
	defer a.mailMu.Unlock()
	x := a.mailFile(id)
	before, _ := json.Marshal(x)
	f(&x)
	b, err := json.MarshalIndent(x, "", " ")
	if err != nil {
		return err
	}
	if now, _ := json.Marshal(x); bytes.Equal(before, now) {
		return nil
	}
	_, err = a.files.Write(people.Path(id, mailRules), b, nil)
	a.changed()
	return err
}

// shortHash is a name for a file or folder.
func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:16])
}

func with(l []string, s string, yes bool) []string {
	l = slices.DeleteFunc(slices.Clone(l), func(x string) bool { return x == s })
	if yes {
		l = append(l, s)
	}
	return l
}

// claimMail notes addresses that come from somebody else. had are those that the
// contact has: what the user wrote there counts as confirmed.
func (a *App) claimMail(id person.ID, l, had []string) error {
	if len(l) == 0 {
		return nil
	}
	return a.changeMail(id, func(x *mailFile) {
		// Those that are gone from the contact and the card are forgotten.
		x.Claimed = slices.DeleteFunc(x.Claimed, func(m string) bool { return !slices.Contains(l, m) && !slices.Contains(had, m) })
		for _, m := range l {
			if !slices.Contains(x.Claimed, m) && !slices.Contains(had, m) {
				x.Claimed = append(x.Claimed, m)
				x.Confirmed = with(x.Confirmed, m, false)
			}
		}
	})
}

// claimAdded does so for what a friend adds in a shared address book.
func (a *App) claimAdded(before, after []byte) error {
	read := func(b []byte) vcard.Card { c, _ := vcard.NewDecoder(bytes.NewReader(b)).Decode(); return c }
	now := read(after)
	id, err := person.Parse(now.Value(group.PersonField))
	if err != nil {
		return nil
	}
	had := emails(read(before))
	return a.claimMail(id, slices.DeleteFunc(emails(now), func(m string) bool { return slices.Contains(had, m) }), had)
}

// mailOwners are the contacts with an address.
func (a *App) mailOwners(address string) []mailOwner {
	a.book.mu.Lock()
	defer a.book.mu.Unlock()
	a.readBook()
	return a.book.emails[plainAddress(address)]
}

// mailPerson finds the only person with an address.
func (a *App) mailPerson(address string) (id person.ID, ok bool) {
	for i, o := range a.mailOwners(address) {
		if o.person == (person.ID{}) || i > 0 && o.person != id {
			return person.ID{}, false
		}
		id = o.person
	}
	return id, id != person.ID{}
}

func (a *App) mailOf(id person.ID) (rule string, out []Email) {
	x := a.mailFile(id)
	out = []Email{}
	a.book.mu.Lock()
	c := a.book.cards[a.book.persons[id].path]
	a.book.mu.Unlock()
	for _, m := range c.emails {
		claimed := slices.Contains(x.Claimed, m)
		_, only := a.mailPerson(m)
		out = append(out, Email{m, !claimed || slices.Contains(x.Confirmed, m), claimed, !only})
	}
	if x.Rule == "" {
		x.Rule = send.Direct
	}
	return x.Rule, out
}

func (a *App) setMailRule(id person.ID, rule string) error {
	if !slices.Contains([]string{send.Direct, send.Only, send.Never}, rule) {
		return errors.New("unknown rule for mail")
	}
	return a.changeMail(id, func(x *mailFile) { x.Rule = rule })
}

func (a *App) confirmMail(id person.ID, address string, yes bool) error {
	return a.changeMail(id, func(x *mailFile) {
		m := plainAddress(address)
		x.Confirmed = with(x.Confirmed, m, yes)
		if !yes && !slices.Contains(x.Claimed, m) {
			x.Claimed = append(x.Claimed, m)
		}
	})
}

func (a *App) setMailChoice(kind string, yes bool) error {
	me, ok := a.group.Person()
	if !ok {
		return errNoCard
	}
	if kind != "tell" && kind != "learn" {
		return errors.New("unknown choice")
	}
	return a.changeMail(me, func(x *mailFile) {
		if kind == "tell" {
			x.Silent = !yes
		} else {
			x.Deaf = !yes
		}
	})
}

// mailRule is for send: the rule for a friend, or "" if they are none now.
func (a *App) mailRule(who string) string {
	id, err := person.Parse(who)
	if err != nil {
		return ""
	}
	if p, ok := a.trustedPerson(id); !ok || !p.Link.Met && len(a.friendLinks(p)) == 0 {
		return ""
	}
	if r := a.mailFile(id).Rule; r != "" {
		return r
	}
	return send.Direct
}

// mailFriend is for send: whether mail for an address may go to a friend's device.
func (a *App) mailFriend(address string) (f send.ToFriend, ok bool) {
	id, ok := a.mailPerson(address)
	if !ok {
		return f, false
	}
	x := a.mailFile(id)
	if m := plainAddress(address); slices.Contains(x.Claimed, m) && !slices.Contains(x.Confirmed, m) {
		return f, false
	}
	rule := a.mailRule(id.String())
	return send.ToFriend{Person: id.String(), Only: rule == send.Only}, rule == send.Direct || rule == send.Only
}

// signMail also says whose device it is.
func (a *App) signMail(message []byte) ([]byte, error) {
	message = sign.StripAll(message)
	if me, ok := a.group.Me(); ok && a.group.Certified() && !a.mailFile(me.ID).Silent {
		message = append([]byte(sign.StatementField+": "+me.Statements[a.Profile.ID].String()+"\r\n"), message...)
	}
	return sign.Sign(message, a.Profile.Key)
}

// mailWaiting brings friends that there is a link to what waits for them.
func (a *App) mailWaiting() {
	l := a.node.Friends()
	if len(l) == 0 || !slices.ContainsFunc(send.List(a.files), func(e send.Entry) bool { return len(e.Direct) > 0 }) {
		return
	}
	for _, l := range l {
		a.bringMail(l)
	}
}

func (a *App) bringMail(l *link.Link) {
	a.soon("mail "+l.Peer.Onion(), func() {
		id, ok := a.friendOf(l.Peer)
		if !ok {
			return
		}
		for _, e := range send.List(a.files) {
			if !slices.Contains(e.Pending(a.mailRule), id.String()) {
				continue
			}
			b, _, err := a.files.Read(path.Join(send.Outbox, e.ID+".eml"))
			if err != nil {
				continue // still on its way from another own device
			}
			err = a.handMail(l, b)
			switch {
			case errors.Is(err, errAway):
				return // the next link does it
			case err != nil && strings.HasPrefix(err.Error(), later):
				a.log.Info("a friend's device cannot take mail now", "err", err)
				return
			case err != nil:
				a.log.Warn("a friend's device did not take mail", "err", err)
				err = send.Refused(a.files, e.Item, id.String())
			default:
				err = send.Got(a.files, e.Item, id.String())
			}
			if err != nil {
				a.log.Warn("cannot note how mail was sent", "err", err)
				return
			}
		}
	})
}

func (a *App) handMail(l *link.Link, b []byte) error {
	ch, err := l.Open(mailService, nil)
	if err != nil {
		if errors.Is(err, link.ErrRefused) {
			return err
		}
		return errAway
	}
	defer ch.Close()
	defer time.AfterFunc(mailTime(len(b)), func() { ch.Close() }).Stop()
	if _, err := ch.Write(b); err != nil {
		return errAway
	}
	ch.CloseWrite()
	switch s, err := readAll(ch, 500); {
	case s == "ok":
		return nil
	case err != nil || s == "":
		return errAway
	default:
		return errorOf(clean(s, 200, false))
	}
}

// mailTime allows for a slow link over Tor.
func mailTime(size int) time.Duration {
	return 2*time.Minute + time.Duration(size/10_000)*time.Second
}

func (a *App) receiveMail(l *link.Link, ch link.Channel, _ []byte) {
	defer time.AfterFunc(mailTime(send.MostDirect), func() { ch.Close() }).Stop()
	raw, err := readAll(ch, send.MostDirect+1<<20)
	if err == nil {
		err = a.takeMail(l.Peer, []byte(raw))
	}
	if err != nil {
		a.log.Info("mail of a friend not taken", "err", err)
		fmt.Fprint(ch, clean(err.Error(), 200, false))
		return
	}
	fmt.Fprint(ch, "ok")
}

// directKey names a message that came directly. All own devices that get it
// have the same.
func directKey(raw []byte) string {
	m := sign.Mark(raw)
	if m == "" {
		return ""
	}
	return mail.Incoming("personalsync direct", []byte(m))
}

// signer returns the person whose device signed a mail, as the mail says itself.
func signer(raw []byte, by identity.ID) (s person.Statement, ok bool) {
	text := sign.Statement(raw)
	if text == "" {
		return s, false
	}
	s, err := person.ParseStatement(text)
	return s, err == nil && s.Device == by && !s.Removed
}

func fromOf(raw []byte) (*netmail.Address, error) {
	h, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	l, err := h.Header.AddressList("From")
	if err != nil {
		return nil, err
	}
	if len(l) != 1 {
		return nil, errors.New("it has several senders")
	}
	return l[0], nil
}

// takeMail puts a friend's mail in the inbox. It must be signed by a device of
// theirs, and from an address that is theirs in the user's address book.
// Otherwise a friend could send mail in the name of anybody, which a provider
// would not let through.
func (a *App) takeMail(peer identity.ID, raw []byte) error {
	who, ok := a.friendOf(peer)
	if !ok {
		return errors.New("not allowed")
	}
	by, at, err := sign.Check(raw)
	if err != nil {
		return err
	}
	if s, ok := signer(raw, by); !(ok && s.Person == who) && !a.persons.Get(who).Has(by) {
		return errors.New("that mail is not signed by one of your devices")
	}
	from, err := fromOf(raw)
	if err != nil {
		return err
	}
	if id, ok := a.mailPerson(from.Address); !ok || id != who {
		return errors.New("your address " + from.Address + " is not in the address book here")
	}
	if at.After(time.Now().Add(tooEarly)) {
		return errors.New("the mail is from the future. Is the clock of that device right?")
	}
	key := directKey(raw)
	if a.files.Known(key) || a.files.Known(path.Join(arrivedMail, sign.Mark(raw))) {
		return nil // it is here, by one way or the other
	}
	a.mailMu.Lock()
	day := time.Now().Unix() / (24 * 3600)
	q := a.mailQuota[who]
	if q.day != day {
		q = quota{day: day}
	}
	q.bytes, q.count = q.bytes+len(raw), q.count+1
	full := q.bytes > mostMailBytes || q.count > mostMails
	if !full {
		a.mailQuota[who] = q
	}
	a.mailMu.Unlock()
	if full {
		return errors.New(later + "too much mail in one day")
	}
	if _, err := mail.Deliver(a.files, key, raw, mail.State{Folder: "Inbox", Tags: a.tags(raw, by), Received: at}); err != nil {
		return errors.New(later + err.Error())
	}
	a.log.Info("mail came directly", "from", a.personName(who))
	return nil
}

type quota struct {
	day          int64
	bytes, count int
}

// lookAtMail sees what is fetched from a provider. It says whether the message
// also came directly, and learns who writes.
func (a *App) lookAtMail(raw []byte, folder string) (twice bool, tags []string) {
	mark := sign.Mark(raw)
	if mark == "" {
		return false, nil
	}
	uses, name := mail.Uses(a.files, folder), strings.ToLower(folder)
	if strings.Contains(name, "junk") || strings.Contains(name, "spam") || slices.Contains(uses, mail.Junk) || slices.Contains(uses, mail.Trash) || slices.Contains(uses, mail.Sent) {
		return false, nil
	}
	by, at, err := sign.Check(raw)
	if err != nil {
		return false, nil
	}
	if _, friend := a.friendOf(by); friend && folder == "Inbox" {
		if a.files.Known(directKey(raw)) {
			return true, nil
		}
		a.files.Import(path.Join(arrivedMail, mark), []byte("ok\n"), at)
	}
	a.learn(raw, by, at)
	return false, a.tags(raw, by)
}

// tags are for mail programs, which show them if the user gives them a name and
// a colour there. by is who signed the message.
func (a *App) tags(raw []byte, by identity.ID) []string {
	if by == a.Profile.ID || a.Profile.Trusted(by) {
		return []string{mail.TagSigned}
	}
	switch kind, _ := a.whoSigned(raw, by); kind {
	case "known":
		return []string{mail.TagSigned}
	case "other":
		return []string{mail.TagSuspicious}
	}
	return nil
}

// Writer is somebody known from signed mail only.
type Writer struct {
	ID      string `json:"id"`
	Name    string `json:"name"` // as they write it themselves
	Address string `json:"address"`
	// Contact is who has that address in the address book. If that is another
	// person, Wrong is set: the mail may be a forgery.
	Contact string `json:"contact,omitempty"`
	Wrong   bool   `json:"wrong"`
	Several bool   `json:"several"` // different people have signed with this address
}

type wrote struct {
	Address   string `json:"address"`
	Name      string `json:"name"`
	Statement string `json:"statement"`
}

// learn remembers who says to be behind an address. This makes them known, no
// more. Each finding is a file of its own that no other replaces, so that a
// second person with the same address shows.
func (a *App) learn(raw []byte, by identity.ID, at time.Time) {
	s, ok := signer(raw, by)
	me, has := a.group.Person()
	if !ok || !has || s.Person == me || a.Profile.Trusted(by) || by == a.Profile.ID || a.mailFile(me).Deaf {
		return
	}
	from, err := fromOf(raw)
	if err != nil {
		return
	}
	x := wrote{plainAddress(from.Address), clean(from.Name, 60, false), s.String()}
	b, err := json.Marshal(x)
	if err != nil || len(b) > 4000 {
		return
	}
	dir := path.Join(writersDir, shortHash(x.Address), s.Person.String())
	l := a.files.List(writersDir)
	for _, r := range l {
		if strings.HasPrefix(r.Path, dir+"/") {
			return // one is enough
		}
	}
	p := path.Join(dir, shortHash(string(b))+".json")
	if len(l) >= mostWriters || a.files.Known(p) {
		return
	}
	if _, err := a.files.Import(p, b, at); err != nil {
		a.log.Warn("cannot note who writes", "err", err)
		return
	}
	a.changed()
}

// mailFindings are the findings from signed mail, by address and person.
func (a *App) mailFindings() map[string]map[person.ID]wrote {
	out := map[string]map[person.ID]wrote{}
	for _, r := range a.files.List(writersDir) {
		b, _, err := a.files.Read(r.Path)
		var x wrote
		if err != nil || json.Unmarshal(b, &x) != nil {
			continue
		}
		s, err := person.ParseStatement(x.Statement)
		if err != nil || s.Removed {
			continue
		}
		if out[x.Address] == nil {
			out[x.Address] = map[person.ID]wrote{}
		}
		out[x.Address][s.Person] = x
	}
	return out
}

func (a *App) writers() []Writer {
	out := []Writer{}
	contacts := a.contacts()
	for address, l := range a.mailFindings() {
		owners := a.mailOwners(address)
		for id, x := range l {
			w := Writer{ID: id.String(), Name: x.Name, Address: address, Several: len(l) > 1}
			for _, o := range owners {
				w.Contact = a.contactName(o.path)
				if o.person != (person.ID{}) && o.person != id {
					w.Wrong = true
				}
			}
			if _, known := contacts[id]; known && !w.Wrong && !w.Several {
				continue
			}
			if w.Several && slices.ContainsFunc(owners, func(o mailOwner) bool { return o.person == id }) {
				continue // the user has settled that; the other one is shown as wrong
			}
			out = append(out, w)
		}
	}
	slices.SortFunc(out, func(x, y Writer) int { return strings.Compare(x.Address+x.ID, y.Address+y.ID) })
	return out
}

func (a *App) contactName(p string) string {
	b, _, err := a.files.Read(p)
	if err != nil {
		return ""
	}
	c, err := vcard.NewDecoder(bytes.NewReader(b)).Decode()
	if err != nil {
		return ""
	}
	return clean(c.PreferredValue(vcard.FieldFormattedName), 100, false)
}

// meet puts somebody who is known from mail into the address book, or forgets
// them. It connects nobody.
func (a *App) meet(id person.ID, address string, yes bool) error {
	address = plainAddress(address)
	x, ok := a.mailFindings()[address][id]
	if !ok {
		return errors.New("that person is not known from mail")
	}
	if yes {
		if err := a.addWriter(id, x); err != nil {
			return err
		}
	}
	for _, r := range a.files.List(path.Join(writersDir, shortHash(address), id.String())) {
		if err := a.files.Remove(r.Path, nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	a.changed()
	return nil
}

func (a *App) addWriter(id person.ID, x wrote) error {
	s, err := person.ParseStatement(x.Statement)
	if err != nil {
		return err
	}
	owners := a.mailOwners(x.Address)
	if slices.ContainsFunc(owners, func(o mailOwner) bool { return o.person != (person.ID{}) && o.person != id }) {
		return errors.New("a contact with that address is somebody else")
	}
	key := &vcard.Field{Value: s.String()}
	if _, known := a.contacts()[id]; known {
		return a.record(s)
	}
	if len(owners) == 1 {
		// It is the contact that the user has already.
		b, _, err := a.files.Read(owners[0].path)
		if err != nil {
			return err
		}
		c, err := vcard.NewDecoder(bytes.NewReader(b)).Decode()
		if err != nil {
			return err
		}
		// That the address and the person belong together is what the mail says.
		if err := a.changeMail(id, func(m *mailFile) { m.Claimed = with(m.Claimed, x.Address, true) }); err != nil {
			return err
		}
		c.SetValue(group.PersonField, id.String())
		c[vcard.FieldKey] = append(c[vcard.FieldKey], key)
		text, err := encodeCard(c)
		if err != nil {
			return err
		}
		if _, err := a.files.Write(owners[0].path, []byte(text), nil); err != nil {
			return err
		}
		return a.record(s)
	}
	c := vcard.Card{}
	c.SetValue(vcard.FieldVersion, "4.0")
	name := x.Name
	if name == "" {
		name = x.Address
	}
	c.SetValue(vcard.FieldFormattedName, name)
	c.SetValue(vcard.FieldEmail, x.Address)
	c.SetValue(group.PersonField, id.String())
	c[vcard.FieldKey] = []*vcard.Field{key}
	if err := a.keepCard(id, c); err != nil {
		return err
	}
	return a.record(s)
}

// whoSigned describes the signature of a mail that is not by an own device.
func (a *App) whoSigned(raw []byte, by identity.ID) (kind, name string) {
	var who person.ID
	s, ok := signer(raw, by)
	if ok {
		who = s.Person
	}
	for id, p := range a.persons.All() {
		if p.Has(by) {
			who, ok = id, true
		}
	}
	_, known := a.contacts()[who]
	if from, err := fromOf(raw); err == nil {
		if owner, has := a.mailPerson(from.Address); has && (!ok || owner != who) {
			return "other", a.personName(owner)
		}
	}
	if ok && known {
		return "known", a.personName(who)
	}
	return "unknown", by.Fingerprint()
}

// SentMail tells how a message went.
type SentMail struct {
	ID      string     `json:"id"`
	Subject string     `json:"subject"`
	Time    time.Time  `json:"time"`
	Ways    []send.Way `json:"ways"`
}

func (a *App) sentMail() []SentMail {
	out := []SentMail{}
	for _, r := range send.Reports(a.files) {
		if out = append(out, SentMail{r.ID, r.Subject, r.Created, r.Ways}); len(out) == 10 {
			break
		}
	}
	return out
}
