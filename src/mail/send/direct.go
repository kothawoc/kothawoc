package send

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"personalsync/mail"
	"personalsync/store"
)

// Mail to friends goes straight to their devices. Any of the user's devices may
// bring it: if two do, the friend keeps one. Only the device that the route
// names gives mail to a provider, as before.

// ToFriend is a recipient who can get mail directly.
type ToFriend struct {
	Person string `json:"person"`
	Only   bool   `json:"only,omitempty"` // never through a provider
}

// Rules for a person, as the user has chosen. The empty one means that they are
// no friend, or not any more.
const (
	Direct = "direct" // if possible
	Only   = "only"
	Never  = "never"
)

// patience is how long mail waits for a friend's device before it goes to the
// provider.
var patience = 10 * time.Minute // changed by a test

const (
	gotMark     = "got-" // this and the person's ID is the extension of a file
	refusedMark = "no-"
)

// Got notes that a friend's device has a message, and Refused that it does not
// want it.
func Got(files *store.Store, it Item, person string) error {
	return mark(files, it, gotMark+person)
}
func Refused(files *store.Store, it Item, person string) error {
	return mark(files, it, refusedMark+person)
}

func mark(files *store.Store, it Item, what string) error {
	// Several devices may do this, and then have the same file.
	_, err := files.Import(path.Join(Outbox, it.ID+"."+what), []byte("ok\n"), it.Created)
	return err
}

// Pending are the friends who may still get a message directly.
func (e Entry) Pending(rule func(person string) string) (out []string) {
	if e.Answer.Drop || e.Answer.Account != "" {
		return nil
	}
	for _, r := range e.Status.To {
		if d, ok := e.Direct[r]; ok && !e.Got[d.Person] && !e.Refused[d.Person] && !slices.Contains(out, d.Person) {
			if now := rule(d.Person); now == Direct || now == Only {
				out = append(out, d.Person)
			}
		}
	}
	return out
}

// split says who gets a message by which way now. rule may be nil.
func (e Entry) split(p *Plan, rule func(person string) string) {
	left := 0
	for _, r := range e.Status.To {
		d, ok := e.Direct[r]
		if ok && e.Got[d.Person] {
			continue
		}
		left++
		if !ok || e.Answer.Account != "" {
			p.Provider = append(p.Provider, r)
			continue
		}
		now := Direct
		if rule != nil {
			now = rule(d.Person)
		}
		only := now == Only || d.Only && now == "" || d.Only && rule == nil
		ends := e.Created.Add(patience)
		switch {
		case only && e.Refused[d.Person]:
			p.refused = append(p.refused, r)
		case only:
			p.Waits = append(p.Waits, r)
		case e.Refused[d.Person] || now != Direct || !time.Now().Before(ends):
			p.Provider = append(p.Provider, r)
		default:
			p.Waits, p.Until = append(p.Waits, r), ends
		}
	}
	p.Done = left == 0
}

// Way is how a message went to somebody.
type Way struct {
	To     string `json:"to"`
	Direct bool   `json:"direct"`
}

// Report tells how a message was sent. It is kept for a while.
type Report struct {
	ID      string    `json:"id"`
	Subject string    `json:"subject"`
	Created time.Time `json:"created"`
	Ways    []Way     `json:"ways"`
}

const (
	reports     = mail.Root + "/sent"
	reportsKept = 30 * 24 * time.Hour
)

func (s *Sender) report(e Entry) {
	r := Report{ID: e.ID, Subject: e.Subject, Created: e.Created}
	for _, to := range e.To {
		d, ok := e.Direct[to]
		r.Ways = append(r.Ways, Way{to, ok && s.exists(path.Join(Outbox, e.ID+"."+gotMark+d.Person))})
	}
	if _, err := s.Files.Import(path.Join(reports, e.ID+".json"), encode(r), e.Created); err != nil {
		s.Log.Warn("cannot note how mail was sent", "err", err)
	}
}

func (s *Sender) forgetReports() {
	for _, r := range s.Files.List(reports) {
		if time.Since(time.UnixMilli(r.Modified)) > reportsKept {
			s.Files.Remove(r.Path, nil)
		}
	}
}

// Reports are about the messages that were sent lately, the latest first.
func Reports(files *store.Store) (out []Report) {
	for _, r := range files.List(reports) {
		var x Report
		if b, _, err := files.Read(r.Path); err == nil && json.Unmarshal(b, &x) == nil {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b Report) int { return b.Created.Compare(a.Created) })
	return out
}

// friends finds out which recipients can get a message directly.
func (s *Sender) friends(to []string, size int) map[string]ToFriend {
	if s.Friend == nil || size > MostDirect {
		return nil
	}
	out := map[string]ToFriend{}
	for _, r := range to {
		if f, ok := s.Friend(r); ok {
			out[r] = f
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// MostDirect is the size of the largest message that goes directly.
const MostDirect = 30 << 20

// marks sorts the names of the files about friends by message.
func marks(names []string) (got, refused map[string]map[string]bool) {
	got, refused = map[string]map[string]bool{}, map[string]map[string]bool{}
	for _, n := range names {
		id, ext, _ := strings.Cut(n, ".")
		for prefix, m := range map[string]map[string]map[string]bool{gotMark: got, refusedMark: refused} {
			if who, ok := strings.CutPrefix(ext, prefix); ok {
				if m[id] == nil {
					m[id] = map[string]bool{}
				}
				m[id][who] = true
			}
		}
	}
	return got, refused
}

func refusedText(l []string) string {
	return fmt.Sprintf("it may only go directly, and the device of %s did not take it. They may not have your address among their contacts", strings.Join(l, ", "))
}
