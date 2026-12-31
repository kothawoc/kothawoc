package app

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"
	"unicode/utf8"

	"personalsync/identity"
	"personalsync/link"
)

// clipService puts text on the clipboard of another device. The text follows the
// request, which is empty. The answer is "ok", or why not.
const clipService = "clipboard@personalsync.v1"

const mostClip = 512 << 10 // bytes

// shareClip switches sharing the clipboard with a device on or off. It is needed
// on both: here it means that this one sends to it, and takes from it.
func (a *App) shareClip(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	return a.change(func(r *rules) error {
		r.Clipboard = slices.DeleteFunc(r.Clipboard, func(x string) bool { return x == id })
		if yes {
			r.Clipboard = append(r.Clipboard, id)
		}
		return nil
	})
}

func (a *App) sharesClip(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.rules.Clipboard, id)
}

// ClipChanged tells that the user copied something.
func (a *App) ClipChanged(text string) {
	if text == "" || len(text) > mostClip || !utf8.ValidString(text) {
		return
	}
	h := sha256.Sum256([]byte(text))
	a.mu.Lock()
	same := a.clip == h // also if it just came from another device
	a.clip = h
	to := slices.Clone(a.rules.Clipboard)
	a.mu.Unlock()
	if same {
		return
	}
	for _, id := range to {
		d, err := identity.ParseOnion(id)
		if err != nil {
			continue
		}
		a.wg.Go(func() {
			if err := a.sendClip(d, text); err != nil && !errors.Is(err, errAway) {
				a.log.Info("clipboard not shared", "device", d.Fingerprint(), "err", err)
			}
		})
	}
}

// readClip is called when something was copied. Only then, and only if it is
// shared, the clipboard is looked at.
func (a *App) readClip() {
	a.mu.Lock()
	shared := len(a.rules.Clipboard) > 0
	a.mu.Unlock()
	if !shared {
		return
	}
	if text, err := a.o.GetClipboard(); err == nil {
		a.ClipChanged(text)
	}
}

// SendClip sends text because the user asks for it.
func (a *App) SendClip(id, text string) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if text == "" {
		return errors.New("there is no text on the clipboard")
	}
	if len(text) > mostClip {
		return errors.New("that is too long for the clipboard; send it as a file")
	}
	d, _ := identity.ParseOnion(id)
	err := a.sendClip(d, text)
	if errors.Is(err, errAway) {
		return fmt.Errorf("%s is not connected", DeviceName(a.Profile, d))
	}
	return err
}

func (a *App) sendClip(to identity.ID, text string) error {
	ch, err := a.node.Open(to, clipService, nil)
	if errors.Is(err, link.ErrNotLinked) {
		return errAway
	}
	if err != nil {
		return err
	}
	defer ch.Close()
	defer time.AfterFunc(30*time.Second, func() { ch.Close() }).Stop()
	if _, err = io.WriteString(ch, text); err == nil {
		err = ch.CloseWrite()
	}
	b, rerr := io.ReadAll(io.LimitReader(ch, 500))
	if s := string(b); s != "ok" {
		return cmp.Or(errorOf(clean(s, 200, false)), err, rerr, errors.New("no answer"))
	}
	return nil
}

func errorOf(s string) error {
	if s == "" {
		return nil
	}
	return errors.New(s)
}

func (a *App) receiveClip(l *link.Link, ch link.Channel, _ []byte) {
	if a.o.SetClipboard == nil {
		fmt.Fprint(ch, "that device has no clipboard that can be used")
		return
	}
	if !a.sharesClip(l.Peer.Onion()) {
		fmt.Fprint(ch, "sharing the clipboard with this device has to be switched on there too")
		return
	}
	b, err := io.ReadAll(io.LimitReader(ch, mostClip+1))
	if err != nil || len(b) == 0 || len(b) > mostClip || !utf8.Valid(b) {
		fmt.Fprint(ch, "not usable as text")
		return
	}
	h := sha256.Sum256(b)
	a.mu.Lock()
	a.clip = h // so that it is not sent back
	a.mu.Unlock()
	if err := a.o.SetClipboard(string(b)); err != nil {
		a.log.Warn("clipboard", "err", err)
		fmt.Fprint(ch, "that device cannot set its clipboard now")
		return
	}
	fmt.Fprint(ch, "ok")
}
