// Package send accepts mail from programs on this device, keeps it in a
// synced outbox, and sends it through the account that fits its From address.
package send

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	netmail "net/mail"
	"path"
	"slices"
	"strings"
	"time"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/mail"
	"personalsync/mail/account"
	"personalsync/store"
)

// Outbox is the folder with mail that is not sent yet. For each message there
// are these files:
//
//	<id>.eml      the message, signed by the device it was written on
//	<id>.json     Item, written once
//	<id>.route    Route, by the same device: who sends it, and how
//	<id>.answer   Answer, from any device; replaces the route
//	<id>.status   Status, by the device that sends it
//	<id>.got-<person>  a friend has it, from any device
//	<id>.no-<person>   a friend's device does not want it
//
// Settings reach devices at different times. If each worked out by itself who
// sends a message, two could think that they should. So it is written down, and
// only the device named there sends it.
const Outbox = mail.Root + "/outbox"

// Item is a message to send.
type Item struct {
	ID       string              `json:"-"`
	From     string              `json:"from"`     // decides the account
	Envelope string              `json:"envelope"` // for messages about delivery problems
	To       []string            `json:"to"`
	Subject  string              `json:"subject"`
	Created  time.Time           `json:"created"`
	Device   identity.ID         `json:"device"`           // it was written on
	Direct   map[string]ToFriend `json:"direct,omitempty"` // by address
}

// Route says how a message is sent.
type Route struct {
	Account string      `json:"account,omitempty"`
	Device  identity.ID `json:"device,omitzero"`
}

func route(a account.Account, it Item) Route {
	r := Route{Account: a.Name, Device: a.Send.Device}
	if r.Device == (identity.ID{}) {
		r.Device = it.Device
	}
	if a.Holder != (identity.ID{}) {
		r.Device = a.Holder // no other can
	}
	return r
}

// Answer is what the user decided about a message.
type Answer struct {
	Route
	Drop bool `json:"drop,omitempty"`
	// Time makes giving the same answer again count.
	Time time.Time `json:"time"`
}

// Status is how far sending has got.
type Status struct {
	To     []string  `json:"to"` // who has not got it yet
	Tries  int       `json:"tries"`
	Reason string    `json:"reason,omitempty"` // for the last failure
	Failed bool      `json:"failed,omitempty"` // needs the user
	Answer time.Time `json:"answer,omitzero"`  // the answer this came after
}

// Entry is all that is known about a message in the outbox.
type Entry struct {
	Item
	Route        Route
	Answer       Answer
	Status       Status
	Got, Refused map[string]bool // friends
}

// answered reports whether there is an answer that was not acted on yet.
func (e Entry) answered() bool { return !e.Answer.Time.Equal(e.Status.Answer) }

// Plan is what will happen with a message.
type Plan struct {
	Account account.Account
	Device  identity.ID // the only one that may send it; empty if not decided yet
	Ask     string      // why the user has to decide, or empty
	Likely  []string    // accounts to suggest

	Provider []string  // who gets it with the account, now
	Waits    []string  // who should get it directly
	Until    time.Time // when those get it with the account after all; zero for never
	Done     bool      // everybody has it
	refused  []string
}

// Plan works out what is next. rule tells the user's rule for a friend, and may
// be nil if it is not known.
func (e Entry) Plan(accounts []account.Account, rule func(person string) string) Plan {
	p := e.provider(accounts)
	e.split(&p, rule)
	if len(p.Provider) == 0 {
		p.Ask = ""
		if len(p.refused) > 0 {
			p.Ask = refusedText(p.refused)
			if len(p.Likely) == 0 && p.Account.Name != "" {
				p.Likely = []string{p.Account.Name}
			}
		}
	}
	return p
}

// provider is the part about the account.
func (e Entry) provider(accounts []account.Account) (p Plan) {
	r := e.Route
	if e.Answer.Account != "" {
		r = e.Answer.Route
	}
	if r.Account == "" {
		var ok bool
		if p.Account, ok, p.Likely = account.Choose(accounts, e.From); ok {
			return p
		}
		p.Ask = fmt.Sprintf("no account is known for %s", e.From)
		if len(p.Likely) > 1 {
			p.Ask = fmt.Sprintf("several accounts fit %s", e.From)
		}
		return p
	}
	p.Device = r.Device
	i := slices.IndexFunc(accounts, func(a account.Account) bool { return a.Name == r.Account && a.Send.Server != "" })
	if i < 0 {
		p.Ask = fmt.Sprintf("there is no account %q to send with", r.Account)
		return p
	}
	p.Account = accounts[i]
	// The device that wrote it can still change its own route.
	if h := p.Account.Holder; h != (identity.ID{}) && h != p.Device && (e.Answer.Account != "" || p.Device != e.Device) {
		p.Ask = fmt.Sprintf("only another device has the password of account %q now", r.Account)
		p.Likely = []string{p.Account.Name}
		return p
	}
	if e.Status.Failed && !e.answered() {
		p.Ask = "not sent: " + e.Status.Reason
		p.Likely = []string{p.Account.Name}
	}
	return p
}

// read collects the outbox. ids are file names.
func read(names []string, get func(string) ([]byte, error)) (out []Entry) {
	got, refused := marks(names)
	for _, n := range names {
		id, ok := strings.CutSuffix(n, ".json")
		if !ok {
			continue
		}
		e := Entry{Item: Item{ID: id}, Got: got[id], Refused: refused[id]}
		b, err := get(path.Join(Outbox, n))
		if err != nil || json.Unmarshal(b, &e.Item) != nil || len(e.To) == 0 {
			continue
		}
		e.Item.ID = id
		if b, err := get(path.Join(Outbox, id+".route")); err == nil {
			json.Unmarshal(b, &e.Route)
		}
		if b, err := get(path.Join(Outbox, id+".answer")); err == nil {
			json.Unmarshal(b, &e.Answer)
		}
		if b, err := get(path.Join(Outbox, id+".status")); err != nil || json.Unmarshal(b, &e.Status) != nil || len(e.Status.To) == 0 {
			e.Status = Status{To: e.To}
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Entry) int { return a.Created.Compare(b.Created) })
	return out
}

// List reads the outbox of a running store.
func List(files *store.Store) []Entry {
	var names []string
	for _, r := range files.List(Outbox) {
		names = append(names, path.Base(r.Path))
	}
	return read(names, func(p string) ([]byte, error) { b, _, err := files.Read(p); return b, err })
}

// Load reads the outbox in the synced folder from outside.
func Load(d disk.FS) ([]Entry, error) {
	list, err := d.ReadDir(Outbox)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var names []string
	for _, f := range list {
		names = append(names, f.Name())
	}
	return read(names, func(p string) ([]byte, error) { return disk.ReadFile(d, p) }), err
}

// Choose decides, from outside, to send a message with an account. A running
// program acts on it, on whichever device sends for that account.
func Choose(d disk.FS, e Entry, a account.Account) error {
	return answer(d, e.ID, Answer{Route: route(a, e.Item)})
}

// Take decides, from outside, that this device sends a message in place of the one
// that should. If that one has sent it but could not tell yet, it goes out twice.
func Take(d disk.FS, e Entry, a account.Account, self identity.ID) error {
	return answer(d, e.ID, Answer{Route: Route{Account: a.Name, Device: self}})
}

// Drop decides, from outside, not to send a message.
func Drop(d disk.FS, e Entry) error { return answer(d, e.ID, Answer{Route: e.Route, Drop: true}) }

func answer(d disk.FS, id string, a Answer) error {
	a.Time = time.Now().UTC().Round(0)
	return disk.Put(d, ".sync", path.Join(Outbox, id+".answer"), encode(a))
}

func encode(v any) []byte {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		panic(err) // only plain values
	}
	return append(b, '\n')
}

// Add puts a message from a program in the outbox.
func (s *Sender) Add(envelope string, to []string, message []byte) (Item, error) {
	fields, body := mail.SplitHeader(message)
	fields = slices.DeleteFunc(fields, func(f string) bool {
		return mail.FieldIs(f, "Bcc") || mail.FieldIs(f, "Resent-Bcc") || mail.FieldIs(f, "Return-Path")
	})
	m, err := netmail.ReadMessage(bytes.NewReader(mail.JoinHeader(fields, nil)))
	if err != nil {
		return Item{}, err
	}
	from, err := sender(m.Header)
	if err != nil {
		return Item{}, err
	}
	_, domain, _ := strings.Cut(from, "@")
	now := time.Now()
	if m.Header.Get("Date") == "" {
		fields = append(fields, "Date: "+now.Format(time.RFC1123Z)+"\r\n")
	}
	if m.Header.Get("Message-Id") == "" {
		fields = append(fields, "Message-ID: <"+rand.Text()+"@"+domain+">\r\n")
	}
	if envelope == "" {
		envelope = from
	}
	it := Item{
		ID: strings.ToLower(rand.Text()[:10]), From: from, Envelope: envelope, To: to,
		Subject: subject(m.Header.Get("Subject")), Created: now.UTC(), Device: s.Self,
		Direct: s.friends(to, len(body)),
	}
	message, err = s.Sign(mail.SevenBit(mail.JoinHeader(fields, body)))
	if err != nil {
		return Item{}, err
	}
	// The .json last: the message counts from then on.
	if _, err := s.Files.Write(path.Join(Outbox, it.ID+".eml"), message, nil); err != nil {
		return Item{}, err
	}
	_, err = s.Files.Write(path.Join(Outbox, it.ID+".json"), encode(it), nil)
	return it, err
}

// sender returns the address that a message is from.
func sender(h netmail.Header) (string, error) {
	list, err := h.AddressList("From")
	if err != nil {
		return "", fmt.Errorf("From: %w", err)
	}
	if len(list) == 1 {
		return list[0].Address, nil
	}
	one, err := h.AddressList("Sender") // required if there are several
	if err != nil || len(one) != 1 {
		return "", errors.New("several From addresses need one Sender")
	}
	return one[0].Address, nil
}

// tidy removes what is left if the program was stopped while it added or
// removed a message.
func (s *Sender) tidy() {
	s.forgetReports()
	for _, r := range s.Files.List(Outbox) {
		ext := path.Ext(r.Path)
		id := strings.TrimSuffix(r.Path, ext)
		if ext == ".json" || s.exists(id+".json") {
			continue
		}
		// If there never was a .json it may still come, from this program or
		// through sync. Only what this device did not finish is removed.
		mine := r.By == s.Self && time.Since(time.UnixMilli(r.Modified)) > unfinished
		if s.Files.Known(id+".json") || mine {
			if err := s.Files.Remove(r.Path, nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
				s.Log.Error("cannot tidy the outbox", "err", err)
			}
		}
	}
}

// forget removes a message from the outbox.
func (s *Sender) forget(id string) error {
	// The .json first, as without it nothing is sent.
	names := []string{path.Join(Outbox, id+".json")}
	for _, r := range s.Files.List(Outbox) {
		if strings.HasPrefix(r.Path, path.Join(Outbox, id+".")) && r.Path != names[0] {
			names = append(names, r.Path)
		}
	}
	for _, p := range names {
		if err := s.Files.Remove(p, nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
