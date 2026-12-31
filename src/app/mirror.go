package app

import (
	"cmp"
	"errors"
	"slices"
	"time"

	"personalsync/identity"
)

// mirrorService shows the notifications of a phone's apps on a computer. The
// phone says what there is, the computer what to do about it.
const mirrorService = "mirror@personalsync.v1"

const (
	mostMirrored = 50
	freshNote    = time.Minute // older ones are listed, but not popped up
)

// AppNote is a notification of an app on a phone.
type AppNote struct {
	Key      string `json:"key"` // Android's
	App      string `json:"app"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	Time     int64  `json:"time"` // in ms
	CanReply bool   `json:"canReply"`
}

type mirrorMessage struct {
	// From the phone:
	Reset   bool     `json:"reset,omitempty"` // forget all; the rest follows
	Allowed bool     `json:"allowed,omitempty"`
	Add     *AppNote `json:"add,omitempty"`
	Quiet   bool     `json:"quiet,omitempty"`
	Gone    string   `json:"gone,omitempty"`
	// From the computer:
	Dismiss string `json:"dismiss,omitempty"`
	Reply   string `json:"reply,omitempty"`
	Text    string `json:"text,omitempty"`
}

// mirrorTo is what a device was told so far.
type mirrorTo struct {
	busy, again bool
	begun       bool
	sent        map[string]AppNote
}

func cleanNote(n AppNote) AppNote {
	n.App, n.Title, n.Text = clean(n.App, 60, false), clean(n.Title, maxTitle, false), clean(n.Text, maxText, true)
	return n
}

// allowMirror lets a device see the notifications of this phone, and dismiss and
// answer them.
func (a *App) allowMirror(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if a.o.Mirror == nil && yes {
		return errors.New("this device has no notifications to show elsewhere")
	}
	err := a.change(func(r *rules) error {
		r.Mirror = slices.DeleteFunc(r.Mirror, func(x string) bool { return x == id })
		if yes {
			r.Mirror = append(r.Mirror, id)
		}
		return nil
	})
	if d, perr := identity.ParseOnion(id); perr == nil && err == nil {
		a.mirror(d, true)
	}
	return err
}

// mirrorNow takes the list of what the phone shows now.
func (a *App) mirrorNow(l []AppNote) {
	slices.SortFunc(l, func(x, y AppNote) int { return cmp.Compare(y.Time, x.Time) })
	l = l[:min(len(l), mostMirrored)]
	m := map[string]AppNote{}
	for _, n := range l {
		if n.Key != "" && len(n.Key) < 1000 {
			m[n.Key] = cleanNote(n)
		}
	}
	a.mu.Lock()
	a.appNotes = m
	to := slices.Clone(a.rules.Mirror)
	a.mu.Unlock()
	for _, id := range to {
		if d, err := identity.ParseOnion(id); err == nil {
			a.mirror(d, false)
		}
	}
}

// mirror brings a device up to date. Only one does so at a time, to keep the
// order.
func (a *App) mirror(to identity.ID, afresh bool) {
	if a.o.Mirror == nil {
		return
	}
	id := to.Onion()
	a.mu.Lock()
	t := a.mirrors[id]
	if t == nil {
		t = &mirrorTo{}
		a.mirrors[id] = t
	}
	if afresh {
		t.begun = false
	}
	t.again = true
	busy := t.busy
	t.busy = true
	a.mu.Unlock()
	if busy {
		return
	}
	a.wg.Go(func() {
		for {
			a.mu.Lock()
			if !t.again {
				t.busy = false
				a.mu.Unlock()
				return
			}
			t.again = false
			a.mu.Unlock()
			if err := a.mirrorOnce(to, t); err != nil {
				a.mu.Lock()
				t.begun = false // with the next link
				a.mu.Unlock()
				if !errors.Is(err, errAway) {
					a.log.Info("notifications not shown", "device", to.Fingerprint(), "err", err)
				}
			}
		}
	})
}

func (a *App) mirrorOnce(to identity.ID, t *mirrorTo) error {
	a.mu.Lock()
	allowed, begun, now := slices.Contains(a.rules.Mirror, to.Onion()), t.begun, a.appNotes
	t.begun = true
	a.mu.Unlock()
	if !allowed {
		now = nil
	}
	if !begun {
		t.sent = map[string]AppNote{}
		if err := a.tell(to, mirrorService, mirrorMessage{Reset: true, Allowed: allowed}); err != nil {
			return err
		}
	}
	for key := range t.sent {
		if _, ok := now[key]; !ok {
			if err := a.tell(to, mirrorService, mirrorMessage{Gone: key}); err != nil {
				return err
			}
			delete(t.sent, key)
		}
	}
	for key, n := range now {
		if t.sent[key] == n {
			continue
		}
		old := time.Since(time.UnixMilli(n.Time)) > freshNote
		if err := a.tell(to, mirrorService, mirrorMessage{Add: &n, Quiet: old}); err != nil {
			return err
		}
		t.sent[key] = n
	}
	return nil
}

func (a *App) receiveMirror(from identity.ID, m mirrorMessage) error {
	id := from.Onion()
	if m.Dismiss != "" || m.Reply != "" {
		a.mu.Lock()
		allowed := slices.Contains(a.rules.Mirror, id)
		a.mu.Unlock()
		if a.o.Mirror == nil || !allowed {
			return errors.New("it has to be allowed on the phone first, in what it shows about this device")
		}
		if m.Dismiss != "" {
			return a.o.Mirror("dismiss", m.Dismiss, "")
		}
		return a.o.Mirror("reply", m.Reply, clean(m.Text, maxText, true))
	}
	noteID := func(key string) string { return "app " + id + key }
	var gone []string
	a.mu.Lock()
	l := a.mirrored[id]
	switch {
	case m.Reset:
		for key := range l {
			gone = append(gone, key)
		}
		delete(a.mirrored, id)
		if m.Allowed {
			a.mirrored[id] = map[string]AppNote{}
		}
	case l == nil:
		a.mu.Unlock()
		return errors.New("out of order")
	case m.Gone != "":
		delete(l, m.Gone)
		gone = []string{m.Gone}
	case m.Add != nil:
		if len(l) >= 2*mostMirrored {
			a.mu.Unlock()
			return errors.New("too many")
		}
		l[m.Add.Key] = cleanNote(*m.Add)
	}
	a.mu.Unlock()
	a.changed()
	if a.o.Notify == nil {
		return nil
	}
	for _, key := range gone {
		a.o.Notify(Note{ID: noteID(key), Gone: true})
	}
	if m.Add == nil || m.Quiet || a.muted(from) {
		return nil
	}
	n, name := cleanNote(*m.Add), DeviceName(a.Profile, from)
	a.o.Notify(Note{
		ID: noteID(n.Key), From: n.App + " (" + name + ")", Title: cmp.Or(n.Title, n.App), Text: n.Text,
		Buttons: []Button{{"dismiss", "Dismiss"}},
		Act: func(key string) {
			if key == "dismiss" {
				if err := a.mirrorDo(id, n.Key, "", false); err != nil {
					a.log.Info("notification not dismissed", "err", err)
				}
			}
		},
	})
	return nil
}

// mirrorDo dismisses a notification on a phone, or answers it.
func (a *App) mirrorDo(id, key, text string, reply bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	m := mirrorMessage{Dismiss: key}
	if reply {
		if text == "" {
			return errors.New("there is no text")
		}
		if len(text) > maxText {
			return errors.New("that is too long")
		}
		m = mirrorMessage{Reply: key, Text: text}
	}
	d, _ := identity.ParseOnion(id)
	return a.named(d, a.tell(d, mirrorService, m))
}

// gone forgets what is only known of devices that are connected.
func (a *App) gone(from identity.ID) {
	if a.linkedNow()[from] {
		return // by another link
	}
	a.callAway(from)
	id := from.Onion()
	a.mu.Lock()
	l := a.mirrored[id]
	delete(a.mirrored, id)
	delete(a.statuses, id)
	a.mu.Unlock()
	if a.o.Notify != nil {
		for key := range l {
			a.o.Notify(Note{ID: "app " + id + key, Gone: true})
		}
	}
}

func (a *App) allowsMirror(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.rules.Mirror, id)
}
