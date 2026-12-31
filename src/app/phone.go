package app

import (
	"errors"
	"os"
	"path/filepath"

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
	s := &phone.Sync{Store: a.files, System: a.o.Phone, Copies: copies, Log: a.log, Report: func(problem string) {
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

// PhoneChanged tells that an app may have changed the calendar or contacts.
func (a *App) PhoneChanged() {
	select {
	case a.look <- struct{}{}:
	default:
	}
}
