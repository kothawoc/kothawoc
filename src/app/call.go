package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"personalsync/identity"
	"personalsync/link"
)

// callService is for phone calls. The extra data is a callMessage: what a phone
// is doing now, or what it is to do. The answer is "ok", or why not.
const callService = "call@personalsync.v1"

// Call is what a phone is doing.
type Call struct {
	// Phase is "ringing", "active" or empty.
	Phase  string `json:"phase"`
	Number string `json:"number"` // empty if it is hidden, or not known
	Name   string `json:"name"`   // from the phone's contacts
	// Missed is set after ringing without an answer.
	Missed bool `json:"missed"`
}

type callMessage struct {
	Call    *Call  `json:"call,omitempty"`
	Time    int64  `json:"time,omitempty"`    // when that was; what is older does not count
	Allowed bool   `json:"allowed,omitempty"` // whether the receiver may do something about it
	Do      string `json:"do,omitempty"`      // one of callActions
	Number  string `json:"number,omitempty"`  // for dial and text
	Text    string `json:"text,omitempty"`
	// Missed are the calls that the receiver was not there to hear of.
	Missed []missedCall `json:"missed,omitempty"`
}

type missedCall struct {
	Number string `json:"number"`
	Name   string `json:"name"`
	Time   int64  `json:"time"` // in ms
}

const mostMissed = 20 // that a phone remembers for each device

var callActions = []string{"answer", "reject", "mute", "end", "dial"}

// IsCallAction tells whether a phone can be told to do that.
func IsCallAction(s string) bool { return s != "dial" && slices.Contains(callActions, s) }

// phoneOf is what a computer knows about the calls of a phone.
type phoneOf struct {
	call Call
	time int64
}

// allowCalls lets a device see the calls of this phone, answer them and make some.
func (a *App) allowCalls(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if a.o.Calls == nil && yes {
		return errors.New("this device makes no calls")
	}
	err := a.change(func(r *rules) error { r.Calls = listed(r.Calls, id, yes); return nil })
	if err == nil && !yes {
		a.mu.Lock()
		delete(a.missed, id)
		a.mu.Unlock()
	}
	if d, perr := identity.ParseOnion(id); perr == nil && err == nil {
		a.wg.Go(func() { a.tellCall(d) })
	}
	return err
}

func (a *App) allowsCalls(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.rules.Calls, id)
}

// callNow takes what Android tells about this phone.
func (a *App) callNow(phase, number, name string) error {
	if phase != "" && phase != "ringing" && phase != "active" {
		return errors.New("no such phase")
	}
	c := Call{Phase: phase, Number: clean(number, 40, false), Name: clean(name, 100, false)}
	a.mu.Lock()
	old := a.call
	if c.Phase == old.Phase || c.Phase == "active" { // it may come twice, once without the number
		c.Number, c.Name = cmp.Or(c.Number, old.Number), cmp.Or(c.Name, old.Name)
	}
	if c.Phase == "" {
		c = Call{Number: old.Number, Name: old.Name, Missed: old.Phase == "ringing" && !a.rejected || old.Phase == "" && old.Missed}
	}
	if c.Phase != "ringing" || old.Phase != "ringing" {
		a.rejected = false
	}
	if c == old {
		a.mu.Unlock()
		return nil
	}
	a.call = c
	a.callTime = max(time.Now().UnixMilli(), a.callTime+1)
	missed := missedCall{c.Number, c.Name, a.callTime}
	to := slices.Clone(a.rules.Calls)
	a.mu.Unlock()
	for _, id := range to {
		d, err := identity.ParseOnion(id)
		if err != nil {
			continue
		}
		a.wg.Go(func() {
			if a.tellCall(d) == nil || !c.Missed || old.Phase != "ringing" {
				return
			}
			a.mu.Lock()
			if slices.Contains(a.rules.Calls, id) {
				l := append(a.missed[id], missed)
				slices.SortFunc(l, func(x, y missedCall) int { return cmp.Compare(x.Time, y.Time) })
				a.missed[id] = l[max(0, len(l)-mostMissed):]
			}
			a.mu.Unlock()
			a.tellCall(d) // it may have connected just before
		})
	}
	return nil
}

// tellCall tells a device what this phone is doing, and whether it may do
// something about it. It also tells of calls that it has missed.
func (a *App) tellCall(to identity.ID) error {
	if a.o.Calls == nil {
		return nil
	}
	id := to.Onion()
	a.mu.Lock()
	m := callMessage{Call: &Call{}, Time: a.callTime, Allowed: slices.Contains(a.rules.Calls, id)}
	if m.Allowed {
		m.Missed = slices.Clone(a.missed[id])
		c := a.call
		m.Call = &c
	}
	a.mu.Unlock()
	err := a.sendCall(to, m)
	if err == nil && len(m.Missed) > 0 { // until then it is not sure that they have arrived
		a.mu.Lock()
		a.missed[id] = slices.DeleteFunc(a.missed[id], func(c missedCall) bool { return slices.Contains(m.Missed, c) })
		a.mu.Unlock()
	}
	if err != nil && !errors.Is(err, errAway) {
		a.log.Info("calls not shown", "device", to.Fingerprint(), "err", err)
	}
	return err
}

func (a *App) sendCall(to identity.ID, m callMessage) error { return a.tell(to, callService, m) }

// callDo tells a phone to do something.
func (a *App) callDo(id, action, number string) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if !slices.Contains(callActions, action) {
		return errors.New("a phone cannot do that")
	}
	if action == "dial" {
		var err error
		if number, err = dialable(number); err != nil {
			return err
		}
	}
	d, _ := identity.ParseOnion(id)
	return a.named(d, a.sendCall(d, callMessage{Do: action, Number: number}))
}

// sendText sends a text message with a phone. Whoever may call may do this.
func (a *App) sendText(id, number, text string) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	number, err := dialable(number)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("there is no text")
	}
	if len(text) > maxText {
		return errors.New("that is too long")
	}
	d, _ := identity.ParseOnion(id)
	return a.named(d, a.sendCall(d, callMessage{Do: "text", Number: number, Text: text}))
}

// dialable leaves only what is a number. Codes with * and # can change how a
// phone is set up, such as where its calls go.
func dialable(s string) (string, error) {
	s = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", "/", "", ".", "", "\u00a0", "").Replace(strings.TrimPrefix(s, "tel:"))
	digits := strings.TrimPrefix(s, "+")
	if len(digits) < 2 || len(digits) > 20 || strings.Trim(digits, "0123456789") != "" {
		return "", errors.New("that is not a telephone number")
	}
	return s, nil
}

func (a *App) receiveCall(l *link.Link, ch link.Channel, extra []byte) {
	var m callMessage
	if json.Unmarshal(extra, &m) != nil {
		fmt.Fprint(ch, "not understood")
		return
	}
	if m.Call != nil {
		a.phoneCall(l.Peer, m)
		fmt.Fprint(ch, "ok")
		return
	}
	switch {
	case a.o.Calls == nil:
		fmt.Fprint(ch, "that device makes no calls")
		return
	case !a.allowsCalls(l.Peer.Onion()):
		fmt.Fprint(ch, "it has to be allowed on the phone first, in what it shows about this device")
		return
	case m.Do == "text" && a.o.Text == nil:
		fmt.Fprint(ch, "that device sends no texts")
		return
	case m.Do != "text" && !slices.Contains(callActions, m.Do):
		fmt.Fprint(ch, "that phone cannot do that")
		return
	}
	if m.Do == "dial" || m.Do == "text" {
		n, err := dialable(m.Number)
		if err != nil {
			fmt.Fprint(ch, err)
			return
		}
		m.Number = n
	}
	a.log.Info("call", "do", m.Do, "device", l.Peer.Fingerprint())
	reject := func(yes bool) {
		a.mu.Lock()
		a.rejected = yes && a.call.Phase == "ringing"
		a.mu.Unlock()
	}
	if m.Do == "reject" { // so that it does not count as missed
		reject(true)
	}
	do := func() error { return a.o.Calls(m.Do, m.Number) }
	if m.Do == "text" {
		do = func() error { return a.o.Text(m.Number, clean(m.Text, maxText, true)) }
	}
	if err := do(); err != nil {
		reject(false)
		a.log.Warn("call", "err", err)
		fmt.Fprint(ch, clean(err.Error(), 200, false))
		return
	}
	fmt.Fprint(ch, "ok")
}

// phoneCall takes what a phone says about its calls.
func (a *App) phoneCall(from identity.ID, m callMessage) {
	id, c := from.Onion(), *m.Call
	c.Number, c.Name = clean(c.Number, 40, false), clean(c.Name, 100, false)
	if c.Phase != "ringing" && c.Phase != "active" {
		c.Phase = ""
	}
	a.mu.Lock()
	old := a.phones[id]
	if old != nil && m.Time < old.time {
		a.mu.Unlock()
		return
	}
	if m.Allowed {
		a.phones[id] = &phoneOf{call: c, time: m.Time}
	} else {
		delete(a.phones, id)
	}
	a.mu.Unlock()
	a.changed()
	if m.Allowed {
		a.showMissed(from, m.Missed)
	}
	var was Call
	if old != nil {
		was = old.call
	}
	if was == c {
		return
	}
	a.hush()
	a.showCall(from, was, c)
}

// hush pauses what plays here during a call of a phone, and lets it go on after.
func (a *App) hush() {
	if a.o.Media == nil {
		return
	}
	a.soon("hush", func() {
		a.mu.Lock()
		calling := false
		for _, p := range a.phones {
			calling = calling || p.call.Phase != ""
		}
		action, l := "", []string(nil)
		switch {
		case calling && a.hushed == nil && !a.rules.KeepPlaying:
			action, a.hushed = "pause", []string{}
			for _, p := range a.players {
				if p.Playing {
					a.hushed = append(a.hushed, p.ID)
				}
			}
			l = a.hushed
		case !calling:
			action, l, a.hushed = "resume", a.hushed, nil
		}
		a.mu.Unlock()
		for _, id := range l {
			if err := a.o.Media(id, action, 0); err != nil {
				a.log.Info("a player did not "+action, "err", err)
			}
		}
	})
}

func (a *App) keepPlaying(yes bool) error {
	return a.change(func(r *rules) error { r.KeepPlaying = yes; return nil })
}

// showCall shows a call, or takes it away if it is over.
func (a *App) showCall(from identity.ID, was, c Call) {
	if a.o.Notify == nil || a.muted(from) {
		return
	}
	id := from.Onion()
	n := Note{ID: "call " + id, From: DeviceName(a.Profile, from), Title: cmp.Or(c.Name, c.Number, "Unknown number")}
	number := ""
	if c.Name != "" {
		number = c.Number
	}
	switch {
	case c.Phase == "ringing":
		n.Text, n.Urgent = strings.TrimSpace("Is calling. "+number), true
		n.Buttons = []Button{{"answer", "Answer"}, {"reject", "Reject"}, {"mute", "Mute"}}
	case c.Phase == "active":
		n.Text, n.Urgent = strings.TrimSpace("On the phone. You speak there. "+number), true
		n.Buttons = []Button{{"end", "Hang up"}}
	case was.Phase == "ringing" && c.Missed:
		n.Text = strings.TrimSpace("Called, and was not answered. " + number)
	case was.Phase != "":
		n = Note{ID: n.ID, Gone: true}
	default:
		return
	}
	if n.Buttons != nil {
		n.Act = func(key string) {
			if !IsCallAction(key) {
				return
			}
			if err := a.callDo(id, key, ""); err != nil {
				a.o.Notify(Note{ID: "call problem", From: n.From, Title: "The phone did not do that", Text: err.Error()})
			}
		}
	}
	if err := a.o.Notify(n); err != nil {
		a.log.Info("cannot show a call", "err", err)
	}
}

// showMissed tells of calls that came while this device was away from the phone.
func (a *App) showMissed(from identity.ID, l []missedCall) {
	l = l[max(0, len(l)-mostMissed):]
	id := from.Onion()
	a.mu.Lock()
	// It tells them again if the link broke before it heard that they have arrived.
	l = slices.DeleteFunc(l, func(c missedCall) bool { return slices.Contains(a.missedShown[id], c) })
	shown := append(a.missedShown[id], l...)
	a.missedShown[id] = shown[max(0, len(shown)-2*mostMissed):]
	a.mu.Unlock()
	if len(l) == 0 || a.o.Notify == nil || a.muted(from) {
		return
	}
	who := func(c missedCall) string {
		return cmp.Or(clean(c.Name, 100, false), clean(c.Number, 40, false), "Unknown number")
	}
	when := func(c missedCall) string {
		t := time.UnixMilli(c.Time)
		if t.Format(time.DateOnly) == time.Now().Format(time.DateOnly) {
			return t.Format("15:04")
		}
		return t.Format("2006-01-02 15:04")
	}
	n := Note{ID: "missed " + id, From: DeviceName(a.Profile, from)}
	if len(l) == 1 {
		n.Title, n.Text = who(l[0]), "Called at "+when(l[0])+", and was not answered."
		if number := clean(l[0].Number, 40, false); number != n.Title {
			n.Text += " " + number
		}
	} else {
		n.Title = fmt.Sprintf("%d missed calls", len(l))
		var lines []string
		for _, c := range slices.Backward(l) {
			lines = append(lines, when(c)+" "+who(c))
		}
		n.Text = strings.Join(lines, "\n")
	}
	if err := a.o.Notify(n); err != nil {
		a.log.Info("cannot show a call", "err", err)
	}
}

// callAway forgets the call of a phone that is no longer connected.
func (a *App) callAway(from identity.ID) {
	a.mu.Lock()
	p := a.phones[from.Onion()]
	delete(a.phones, from.Onion())
	a.mu.Unlock()
	if p != nil && p.call.Phase != "" {
		a.hush()
		a.showCall(from, p.call, Call{})
	}
}
