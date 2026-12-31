package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"personalsync/identity"
	"personalsync/link"
)

// tell sends a device a small message for a service, and waits until it says
// "ok", or why not. It returns errAway if there is no link.
func (a *App) tell(to identity.ID, service string, message any) error {
	b, err := json.Marshal(message)
	if err != nil {
		return err
	}
	ch, err := a.node.Open(to, service, b)
	if errors.Is(err, link.ErrNotLinked) {
		return errAway
	}
	if err != nil {
		return err
	}
	defer ch.Close()
	defer time.AfterFunc(30*time.Second, func() { ch.Close() }).Stop()
	b, err = io.ReadAll(io.LimitReader(ch, 500))
	if s := string(b); s != "ok" {
		return cmp.Or(errorOf(clean(s, 200, false)), err, errors.New("no answer"))
	}
	return nil
}

// named makes an error say which device is away.
func (a *App) named(to identity.ID, err error) error {
	if errors.Is(err, errAway) {
		return fmt.Errorf("%s is not connected", DeviceName(a.Profile, to))
	}
	return err
}

// told handles messages that were sent with tell.
func told[M any](f func(from identity.ID, m M) error) link.Handler {
	return func(l *link.Link, ch link.Channel, extra []byte) {
		var m M
		if json.Unmarshal(extra, &m) != nil {
			fmt.Fprint(ch, "not understood")
			return
		}
		if err := f(l.Peer, m); err != nil {
			fmt.Fprint(ch, clean(err.Error(), 200, false))
			return
		}
		fmt.Fprint(ch, "ok")
	}
}

func readAll(r io.Reader, most int64) (string, error) {
	b, err := io.ReadAll(io.LimitReader(r, most+1))
	if err == nil && int64(len(b)) > most {
		err = errors.New("too long")
	}
	return string(b), err
}

// tellLarge is tell for a message that is too large to go with the request. The
// other side reads it from the channel.
func (a *App) tellLarge(to identity.ID, service string, message any) error {
	b, err := json.Marshal(message)
	if err != nil {
		return err
	}
	ch, err := a.node.Open(to, service, nil)
	if errors.Is(err, link.ErrNotLinked) {
		return errAway
	}
	if err != nil {
		return err
	}
	defer ch.Close()
	defer time.AfterFunc(time.Minute, func() { ch.Close() }).Stop()
	if _, err := ch.Write(b); err != nil {
		return errAway
	}
	ch.CloseWrite()
	s, err := readAll(ch, 500)
	if s != "ok" {
		return cmp.Or(errorOf(clean(s, 200, false)), err, errAway)
	}
	return nil
}
