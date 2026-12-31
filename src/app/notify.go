package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
}

// Sent is what became of a note on one device.
type Sent struct {
	Device  string `json:"device"`
	Problem string `json:"problem,omitempty"`
}

// SendNote shows a note on one device, or on all others if id is empty. It is
// not kept for devices that are not connected.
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
			if err := a.sendNote(p.ID, b); err != nil {
				out[i].Problem = err.Error()
			}
		})
	}
	wg.Wait()
	return out, nil
}

func (a *App) sendNote(to identity.ID, note []byte) error {
	ch, err := a.node.Open(to, notifyService, note)
	if errors.Is(err, link.ErrNotLinked) {
		return errors.New("not connected")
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
		n.From, n.ID = DeviceName(a.Profile, l.Peer), "" // not for the sender to say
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
