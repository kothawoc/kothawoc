package app

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"
	"unicode/utf8"

	"personalsync/identity"
	"personalsync/link"
)

// The user sends the clipboard to a device by hand. Only where it is switched on
// at both devices, what is copied on one goes to the other by itself.
const (
	// clipService puts text on the clipboard of another device. The text follows the
	// request, a clipMessage. The answer is "ok", or why not.
	clipService = "clipboard@personalsync.v1"
	// autoClipService tells a device whether this one has it switched on.
	autoClipService = "clipboard-auto@personalsync.v1"
)

type clipMessage struct {
	Auto bool `json:"auto,omitempty"`
}

type autoClip struct {
	On    bool `json:"on"`
	Fresh bool `json:"fresh,omitempty"` // the user did that just now
}

const mostClip = 512 << 10 // bytes

// shareClip switches it on or off that this device sends what is copied by itself,
// and takes that of the other. That one asks its user to do the same. Off is also
// the answer no to such a question.
func (a *App) shareClip(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	err := a.change(func(r *rules) error {
		r.Clipboard, r.NoClip = listed(r.Clipboard, id, yes), listed(r.NoClip, id, !yes)
		return nil
	})
	if err != nil {
		return err
	}
	if a.o.Notify != nil {
		a.o.Notify(Note{ID: "clipboard " + id, Gone: true})
	}
	a.tellAutoClip(id, true)
	return nil
}

func (a *App) tellAutoClip(id string, fresh bool) {
	d, err := identity.ParseOnion(id)
	if err != nil {
		return
	}
	a.mu.Lock()
	a.freshClip[id] = a.freshClip[id] || fresh
	a.mu.Unlock()
	a.soon("clipboard "+id, func() {
		a.mu.Lock()
		m := autoClip{On: slices.Contains(a.rules.Clipboard, id), Fresh: a.freshClip[id]}
		a.mu.Unlock()
		err := a.tell(d, autoClipService, m)
		if err == nil {
			a.mu.Lock()
			delete(a.freshClip, id)
			a.mu.Unlock()
		} else if !errors.Is(err, errAway) { // else it is told when it connects
			a.log.Info("cannot ask to share the clipboard", "device", d.Fingerprint(), "err", err)
		}
	})
}

func (a *App) receiveAutoClip(from identity.ID, m autoClip) error {
	id := from.Onion()
	if m.On && m.Fresh { // a new question, whatever the last answer was
		if err := a.change(func(r *rules) error { r.NoClip = listed(r.NoClip, id, false); return nil }); err != nil {
			return err
		}
	}
	a.mu.Lock()
	a.autoClips[id] = m.On
	ask := a.asksClip(id) && (m.Fresh || !a.askedClip[id])
	a.askedClip[id] = a.askedClip[id] || ask
	a.mu.Unlock()
	a.changed()
	if a.o.Notify == nil {
		return nil
	}
	n := Note{ID: "clipboard " + id, Gone: true}
	if ask {
		n = Note{
			ID: n.ID, From: DeviceName(a.Profile, from), Title: "Share the clipboard automatically?",
			Text:    "Text that you copy on one of the two devices then goes to the other at once. You can answer in PersonalSync.",
			Buttons: []Button{{"yes", "Yes"}, {"no", "No"}},
			Act: func(key string) {
				if key != "yes" && key != "no" {
					return
				}
				if err := a.shareClip(id, key == "yes"); err != nil {
					a.log.Warn("clipboard", "err", err)
				}
			},
		}
	} else if m.On {
		return nil
	}
	return a.o.Notify(n)
}

// asksClip tells whether another device waits for an answer. The caller has a.mu.
func (a *App) asksClip(id string) bool {
	return a.autoClips[id] && !slices.Contains(a.rules.Clipboard, id) && !slices.Contains(a.rules.NoClip, id)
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
	to := slices.DeleteFunc(slices.Clone(a.rules.Clipboard), func(id string) bool { return !a.autoClips[id] })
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
			if err := a.sendClip(d, text, true); err != nil && !errors.Is(err, errAway) {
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
	err := a.sendClip(d, text, false)
	if errors.Is(err, errAway) {
		return fmt.Errorf("%s is not connected", DeviceName(a.Profile, d))
	}
	return err
}

func (a *App) sendClip(to identity.ID, text string, auto bool) error {
	m, _ := json.Marshal(clipMessage{Auto: auto})
	ch, err := a.node.Open(to, clipService, m)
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

func (a *App) receiveClip(l *link.Link, ch link.Channel, extra []byte) {
	m := clipMessage{Auto: len(extra) == 0} // as older versions send it
	if len(extra) > 0 && json.Unmarshal(extra, &m) != nil {
		fmt.Fprint(ch, "not understood")
		return
	}
	if a.o.SetClipboard == nil {
		fmt.Fprint(ch, "that device has no clipboard that can be used")
		return
	}
	if m.Auto && !a.sharesClip(l.Peer.Onion()) {
		fmt.Fprint(ch, "sharing the clipboard automatically is not switched on there")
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
	if !m.Auto && a.o.Notify != nil && !a.muted(l.Peer) { // or it would be a surprise
		a.o.Notify(Note{ID: "clip " + l.Peer.Onion(), From: DeviceName(a.Profile, l.Peer), Title: "Sent you its clipboard", Text: "You can paste it now."})
	}
}

// SendCurrent sends what is on the clipboard now. The window system may know that
// better than the core; then that is given.
func (a *App) SendCurrent(id, given string) error {
	if a.o.GetClipboard != nil {
		if text, err := a.o.GetClipboard(); err == nil {
			given = text
		}
	}
	return a.SendClip(id, given)
}
