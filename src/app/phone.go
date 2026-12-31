package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"personalsync/dav"
	"personalsync/phone"
)

var errNoPhone = errors.New("only Android has a calendar and contacts that all apps share")

func (a *App) startPhone(p *part) error {
	if a.o.Phone == nil {
		a.log.Warn("left out", "feature", "phone", "err", errNoPhone)
		return nil
	}
	st := a.Profile.Storage()
	name := "phone"
	if st.Encrypted {
		name = "phone-sealed"
	}
	dir := filepath.Join(a.Profile.State, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	copies, err := st.IndexDisk(dir)
	if err != nil {
		return err
	}
	s := &phone.Sync{Own: a.ownAddresses, Answered: a.answered, Store: a.files, System: a.o.Phone, Copies: copies, Log: a.log, Report: func(problem string) {
		a.mu.Lock()
		a.problem = problem
		a.mu.Unlock()
		a.changed()
	}}
	a.mu.Lock()
	a.inPhone = s
	a.mu.Unlock()
	p.wg.Go(func() {
		defer copies.Close()
		s.Run(p.ctx, a.look)
	})
	return nil
}

// leavePhone takes everything out of Android's calendar and contacts.
func (a *App) leavePhone() error {
	a.mu.Lock()
	s := a.inPhone
	a.inPhone = nil
	a.mu.Unlock()
	var err error
	if s != nil {
		// What was just edited there comes along. If the user no longer allows it,
		// there is nothing to do.
		if err = s.Once(); errors.Is(err, phone.ErrNotAllowed) {
			err = nil
		}
	}
	if err != nil {
		a.log.Warn("some changes made on the phone may be lost", "err", err)
	}
	a.stopPart("phone")
	a.mu.Lock()
	a.problem = ""
	a.mu.Unlock()
	for _, name := range []string{"phone", "phone-sealed"} {
		os.RemoveAll(filepath.Join(a.Profile.State, name))
	}
	return a.o.Phone.Close()
}

func (a *App) phoneNow() (*phone.Sync, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inPhone == nil {
		return nil, errors.New("switch on first that your contacts are shown in the phone's apps")
	}
	return a.inPhone, nil
}

// PhoneSource is where a phone has other contacts.
type PhoneSource struct {
	phone.Source
	Book string `json:"book"` // the name of the address book they would go to
}

func (a *App) phoneSources() ([]PhoneSource, error) {
	s, err := a.phoneNow()
	if err != nil {
		return nil, err
	}
	l, err := s.Sources()
	out := []PhoneSource{}
	for _, x := range l {
		out = append(out, PhoneSource{x, a.bookOf(x)})
	}
	return out, err
}

func (a *App) bookOf(s phone.Source) string {
	if name := clean(s.Name, 100, false); name != "" {
		return name
	}
	return a.Profile.Name()
}

// takeContacts copies the contacts of another account on the phone to an address
// book of its own, so that they can be told apart, and says how many.
func (a *App) takeContacts(from phone.Source) (int, error) {
	s, err := a.phoneNow()
	if err != nil {
		return 0, err
	}
	l, err := dav.Collections(a.files, dav.Contacts)
	if err != nil {
		return 0, err
	}
	key := from.Type + " " + from.Name
	a.mu.Lock()
	id := a.rules.Taken[key]
	a.mu.Unlock()
	name := a.bookOf(from)
	i := slices.IndexFunc(l, func(c dav.Collection) bool { return c.From == "" && c.ID == id })
	if i < 0 { // the same account on another phone of the user
		i = slices.IndexFunc(l, func(c dav.Collection) bool { return c.From == "" && strings.EqualFold(c.Name, name) })
	}
	made := i < 0
	if !made {
		id = l[i].ID
	} else if id, err = dav.Create(a.files, dav.Contacts, name, ""); err != nil {
		return 0, err
	}
	if err := a.change(func(r *rules) error {
		if r.Taken == nil {
			r.Taken = map[string]string{}
		}
		r.Taken[key] = id
		return nil
	}); err != nil {
		return 0, err
	}
	return s.Take(from, id, a.Profile.ID.Onion(), made)
}

// PhoneChanged tells that an app may have changed the calendar or contacts.
func (a *App) PhoneChanged() {
	select {
	case a.look <- struct{}{}:
	default:
	}
}
