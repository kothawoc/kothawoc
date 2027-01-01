package app

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"personalsync/identity"
)

// mirrorService shows the notifications of a phone's apps on a computer. The
// phone says what there is, the computer what to do about it.
const mirrorService = "mirror@personalsync.v1"

const (
	mostMirrored = 50
	mostButtons  = 3           // Android shows no more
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
	// The app's own buttons, those that do something without opening it.
	Buttons [mostButtons]string `json:"buttons"`
	// As with a Player: the name of a picture, and the picture itself from Android.
	Picture string `json:"picture,omitempty"`
	Art     string `json:"art,omitempty"`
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
	Press   string `json:"press,omitempty"`
	Text    string `json:"text,omitempty"` // the answer, or the button
}

// mirrorTo is what a device was told so far.
type mirrorTo struct {
	begun bool
	sent  map[string]AppNote
}

func cleanNote(n AppNote) AppNote {
	n.App, n.Title, n.Text = clean(n.App, 60, false), clean(n.Title, maxTitle, false), clean(n.Text, maxText, true)
	n.Picture, n.Art = thumbName(n.Picture), ""
	for i, b := range n.Buttons {
		n.Buttons[i] = clean(b, 60, false)
	}
	return n
}

// allowMirror lets a device see the notifications of this phone, dismiss and
// answer them, and press their buttons.
func (a *App) allowMirror(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if a.o.Mirror == nil && yes {
		return errors.New("this device has no notifications to show elsewhere")
	}
	err := a.change(func(r *rules) error { r.Mirror = listed(r.Mirror, id, yes); return nil })
	if d, perr := identity.ParseOnion(id); perr == nil && err == nil {
		a.mirror(d, true)
	}
	return err
}

// mirrorNow takes the list of what the phone shows now.
func (a *App) mirrorNow(l []AppNote) {
	slices.SortFunc(l, func(x, y AppNote) int { return cmp.Compare(y.Time, x.Time) })
	l = l[:min(len(l), mostMirrored)]
	m, fresh, use := map[string]AppNote{}, map[string]string{}, map[string][]byte{}
	for i := range l {
		l[i].Picture = a.thumb(l[i].Art, use)
	}
	a.mu.Lock()
	for _, n := range l {
		if n.Key == "" || len(n.Key) >= 1000 {
			continue
		}
		m[n.Key] = cleanNote(n)
		if p := appOf(n.Key); p != "" && a.rules.Apps[p].Name != m[n.Key].App {
			fresh[p] = m[n.Key].App
		}
	}
	a.appNotes = m
	a.offerThumbs(use)
	a.mu.Unlock()
	if len(fresh) > 0 { // to choose from
		if err := a.change(func(r *rules) error {
			if r.Apps == nil {
				r.Apps = map[string]NotingApp{}
			}
			for p, name := range fresh {
				if len(r.Apps) < 1000 {
					r.Apps[p] = NotingApp{Name: name, Hide: r.Apps[p].Hide}
				}
			}
			return nil
		}); err != nil {
			a.log.Warn("cannot save the names of apps", "err", err)
		}
	}
	a.mirrorAll()
}

func (a *App) mirrorAll() {
	a.mu.Lock()
	to := slices.Clone(a.rules.Mirror)
	a.mu.Unlock()
	for _, id := range to {
		if d, err := identity.ParseOnion(id); err == nil {
			a.mirror(d, false)
		}
	}
}

// NotingApp is an app that had a notification on this phone.
type NotingApp struct {
	Name string `json:"name"`
	Hide bool   `json:"hide,omitempty"` // from other devices
}

// appOf finds the app in the key of a notification: user|app|number|tag|uid.
func appOf(key string) string {
	if p := strings.Split(key, "|"); len(p) > 1 {
		return p[1]
	}
	return ""
}

func (a *App) hideApp(app string, yes bool) error {
	err := a.change(func(r *rules) error {
		x, ok := r.Apps[app]
		if !ok {
			return errors.New("there is no such app")
		}
		x.Hide = yes
		r.Apps[app] = x
		return nil
	})
	if err == nil {
		a.mirrorAll()
	}
	return err
}

// mirror brings a device up to date.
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
	a.mu.Unlock()
	a.soon("mirror "+id, func() {
		if err := a.mirrorOnce(to, t); err != nil {
			a.mu.Lock()
			t.begun = false // with the next link
			a.mu.Unlock()
			if !errors.Is(err, errAway) {
				a.log.Info("notifications not shown", "device", to.Fingerprint(), "err", err)
			}
		}
	})
}

func (a *App) mirrorOnce(to identity.ID, t *mirrorTo) error {
	a.mu.Lock()
	allowed, begun, now := slices.Contains(a.rules.Mirror, to.Onion()), t.begun, map[string]AppNote{}
	if allowed {
		for key, n := range a.appNotes {
			if !a.rules.Apps[appOf(key)].Hide {
				now[key] = n
			}
		}
	}
	t.begun = true
	a.mu.Unlock()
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
	if m.Dismiss != "" || m.Reply != "" || m.Press != "" {
		a.mu.Lock()
		allowed := slices.Contains(a.rules.Mirror, id)
		a.mu.Unlock()
		if a.o.Mirror == nil || !allowed {
			return errors.New("it has to be allowed on the phone first, in what it shows about this device")
		}
		if m.Dismiss != "" {
			return a.o.Mirror("dismiss", m.Dismiss, "")
		}
		if m.Press != "" {
			a.mu.Lock()
			n := a.appNotes[m.Press]
			known := m.Text != "" && slices.Contains(n.Buttons[:], m.Text)
			a.mu.Unlock()
			if !known {
				return errors.New("that notification has changed, or is gone")
			}
			return a.o.Mirror("press", m.Press, m.Text)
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
	var reply func(string) error
	if n.CanReply {
		reply = a.answers(name, func(text string) error { return a.mirrorDo(id, n.Key, "reply", text) })
	}
	buttons := []Button{{"dismiss", "Dismiss"}}
	for i, b := range n.Buttons {
		if b != "" {
			buttons = append(buttons, Button{strconv.Itoa(i), b})
		}
	}
	note := Note{
		Reply: reply, Quote: true,
		ID: noteID(n.Key), From: n.App + " (" + name + ")", Title: cmp.Or(n.Title, n.App), Text: n.Text,
		Buttons: buttons,
		Act: func(key string) {
			var err error
			if i, e := strconv.Atoi(key); e == nil && i >= 0 && i < len(n.Buttons) {
				err = a.mirrorDo(id, n.Key, "press", n.Buttons[i])
			} else if key == "dismiss" {
				err = a.mirrorDo(id, n.Key, "dismiss", "")
			}
			if err != nil {
				a.o.Notify(Note{ID: noteID(n.Key) + " failed", From: n.App + " (" + name + ")", Title: "That did not work", Text: err.Error()})
			}
		},
	}
	if n.Picture == "" {
		a.o.Notify(note)
		return nil
	}
	// With its picture, if that comes soon. To add it later would show the note again,
	// even if the user has closed it.
	a.wg.Go(func() {
		note.Picture, _ = a.thumbOf(id, n.Picture, pictureWait)
		still := func() bool {
			a.mu.Lock()
			defer a.mu.Unlock()
			return a.mirrored[id][n.Key] == n
		}
		if still() {
			a.o.Notify(note)
			if !still() {
				a.mu.Lock()
				_, other := a.mirrored[id][n.Key]
				a.mu.Unlock()
				if !other {
					a.o.Notify(Note{ID: note.ID, Gone: true})
				}
			}
		}
	})
	return nil
}

// pictureWait is how long a notification waits for its picture.
const pictureWait = 4 * time.Second

// mirrorDo dismisses a notification on a phone, answers it ("reply") or presses
// one of its buttons.
func (a *App) mirrorDo(id, key, action, text string) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	m := mirrorMessage{Dismiss: key}
	switch action {
	case "press":
		m = mirrorMessage{Press: key, Text: text}
	case "reply":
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
	delete(a.media, id)
	delete(a.speakersOf, id)
	delete(a.mediaAt, id)
	delete(a.autoClips, id)
	delete(a.commands, id)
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
