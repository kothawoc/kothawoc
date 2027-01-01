package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/profile"
)

// notifyService shows a notification on another device. The request is a Note.
// The answer is "ok", or why it is not shown.
const notifyService = "notify@personalsync.v1"

const (
	maxTitle = 200 // characters
	maxText  = 2000
)

// Note is a notification.
type Note struct {
	// ID, if set, replaces an earlier note with the same.
	ID    string `json:"id,omitempty"`
	From  string `json:"from,omitempty"` // name of the device, for the one that shows it
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`

	// The rest is only for notes that this device makes itself.
	Gone    bool             `json:"gone,omitempty"`   // take away the one with this ID
	Urgent  bool             `json:"urgent,omitempty"` // and it stays until then
	Buttons []Button         `json:"-"`
	Picture []byte           `json:"-"` // a small JPEG file
	Act     func(key string) `json:"-"` // when a button is pressed
	// Reply, if set, takes an answer that is written in the note itself, where the
	// desktop can do that. If it fails, the user gets the text back.
	Reply func(text string) error `json:"-"`
	// ReplyLabel is what the button for that says, if not "Reply".
	ReplyLabel string `json:"-"`
	// Quote means that somebody else wrote the title or text, so it is not to be translated.
	Quote bool `json:"-"`
}

// answers makes a note of a Reply. What was typed must not get lost, as the note is
// gone by then.
func (a *App) answers(to string, send func(text string) error) func(string) error {
	return func(text string) error {
		err := send(text)
		if err != nil {
			a.log.Info("answer not sent", "err", err)
			a.o.Notify(Note{From: to, Title: "Your reply was not sent", Text: clean(err.Error(), 200, false) + "\n" + text})
		}
		return err
	}
}

// Button is one of a note, where the desktop can show them.
type Button struct{ Key, Label string }

// Sent is what became of a note on one device.
type Sent struct {
	Device  string `json:"device"`
	Problem string `json:"problem,omitempty"`
	Later   bool   `json:"later,omitempty"` // it is shown when the device connects
}

// waitingFile has the notes for devices that are not connected.
const waitingFile = "notes_waiting"

const (
	waitFor  = 3 * 24 * time.Hour
	mostWait = 50 // for one device; the oldest go first
)

type waitingNote struct {
	To   string    `json:"to"`
	Time time.Time `json:"time"`
	Note Note      `json:"note"`
}

// editWaiting changes the notes that wait. Those that are too old go.
func (a *App) editWaiting(f func([]waitingNote) []waitingNote) error {
	a.waiting.Lock()
	defer a.waiting.Unlock()
	var list []waitingNote
	b, err := a.Profile.ReadSecret(waitingFile)
	if err == nil {
		err = json.Unmarshal(b, &list)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		a.log.Warn("notifications that waited are lost", "err", err)
	}
	was := len(list)
	list = f(slices.DeleteFunc(list, func(w waitingNote) bool { return time.Since(w.Time) > waitFor }))
	if len(list) == 0 && was == 0 {
		return nil
	}
	if b, err = json.Marshal(list); err != nil {
		return err
	}
	return a.Profile.WriteSecret(waitingFile, b)
}

func (a *App) keepNote(to identity.ID, n Note) error {
	return a.editWaiting(func(list []waitingNote) []waitingNote {
		mine := func(w waitingNote) bool { return w.To == to.Onion() }
		n1 := 0
		for _, w := range list {
			if mine(w) {
				n1++
			}
		}
		if n1 >= mostWait {
			i := slices.IndexFunc(list, mine)
			list = slices.Delete(list, i, i+1)
		}
		return append(list, waitingNote{to.Onion(), time.Now(), n})
	})
}

// sendWaiting sends a device what has waited for it.
func (a *App) sendWaiting(to identity.ID) {
	var mine []waitingNote
	take := func(list []waitingNote) []waitingNote {
		return slices.DeleteFunc(list, func(w waitingNote) bool {
			if w.To == to.Onion() {
				mine = append(mine, w)
				return true
			}
			return false
		})
	}
	if err := a.editWaiting(take); err != nil {
		a.log.Warn("notifications that wait", "err", err)
	}
	for i, w := range mine {
		b, err := json.Marshal(w.Note)
		if err == nil {
			err = a.sendNote(to, b)
		}
		if errors.Is(err, errAway) { // gone again
			a.editWaiting(func(list []waitingNote) []waitingNote { return append(mine[i:], list...) })
			return
		}
		if err != nil {
			a.log.Info("a notification was not shown", "device", to.Fingerprint(), "err", err)
		}
	}
}

var errAway = errors.New("not connected")

// SendNote shows a note on one device, or on all others if id is empty. For
// devices that are not connected it is kept for some days.
func (a *App) SendNote(id, title, text string) ([]Sent, error) {
	n := Note{Title: clean(title, maxTitle, false), Text: clean(text, maxText, true)}
	if n.Title == "" {
		return nil, errors.New("a notification needs a title")
	}
	b, err := json.Marshal(n)
	if err != nil {
		return nil, err
	}
	peers, err := a.Profile.Peers()
	if err != nil {
		return nil, err
	}
	if id != "" {
		if err := a.trusted(id); err != nil {
			return nil, err
		}
		d, _ := identity.ParseOnion(id)
		peers = []profile.Peer{{ID: d, Name: DeviceName(a.Profile, d)}}
	}
	out := make([]Sent, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		wg.Go(func() {
			out[i].Device = p.Name
			err := a.sendNote(p.ID, b)
			if errors.Is(err, errAway) {
				if err = a.keepNote(p.ID, n); err == nil {
					out[i].Later = true
				}
			}
			if err != nil {
				out[i].Problem = err.Error()
			}
		})
	}
	wg.Wait()
	return out, nil
}

func (a *App) sendNote(to identity.ID, note []byte) error {
	ch, err := a.node.Open(to, notifyService, note)
	if err != nil && !errors.Is(err, link.ErrRefused) {
		return errAway // or it has just gone
	}
	if err != nil {
		return err
	}
	defer ch.Close()
	defer time.AfterFunc(30*time.Second, func() { ch.Close() }).Stop()
	b, err := io.ReadAll(io.LimitReader(ch, 500))
	if err != nil {
		return err
	}
	if s := string(b); s != "ok" {
		return errors.New(cmp.Or(clean(s, 200, false), "no answer"))
	}
	return nil
}

func (a *App) receiveNote(l *link.Link, ch link.Channel, extra []byte) {
	var n Note
	switch {
	case a.o.Notify == nil:
		fmt.Fprint(ch, "that device has no screen")
	case a.muted(l.Peer):
		fmt.Fprint(ch, "that device does not show notifications from this one")
	case json.Unmarshal(extra, &n) != nil:
		fmt.Fprint(ch, "not a notification")
	default:
		n.Title, n.Text = clean(n.Title, maxTitle, false), clean(n.Text, maxText, true)
		n = Note{From: DeviceName(a.Profile, l.Peer), Title: n.Title, Text: n.Text, Quote: true} // the rest is not for the sender to say
		if err := a.o.Notify(n); err != nil {
			a.log.Warn("cannot show a notification", "err", err)
			fmt.Fprint(ch, "that device cannot show it now")
			return
		}
		fmt.Fprint(ch, "ok")
	}
}

// clean makes text of another device safe to show.
func clean(s string, most int, lines bool) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && lines:
			return r
		case unicode.IsSpace(r):
			return ' '
		case r == 0x200c || r == 0x200d: // joiners, for some scripts and emoji
		case !unicode.IsGraphic(r):
			return -1 // also marks that change the direction of text
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if r := []rune(s); len(r) > most {
		s = string(r[:most-1]) + "…"
	}
	return strings.TrimSpace(s)
}
