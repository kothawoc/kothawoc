package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	Number  string `json:"number,omitempty"`  // for dial
}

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
	err := a.change(func(r *rules) error {
		r.Calls = slices.DeleteFunc(r.Calls, func(x string) bool { return x == id })
		if yes {
			r.Calls = append(r.Calls, id)
		}
		return nil
	})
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
	to := slices.Clone(a.rules.Calls)
	a.mu.Unlock()
	for _, id := range to {
		if d, err := identity.ParseOnion(id); err == nil {
			a.wg.Go(func() { a.tellCall(d) })
		}
	}
	return nil
}

// tellCall tells a device what this phone is doing, and whether it may do
// something about it.
func (a *App) tellCall(to identity.ID) {
	if a.o.Calls == nil {
		return
	}
	a.mu.Lock()
	m := callMessage{Call: &Call{}, Time: a.callTime, Allowed: slices.Contains(a.rules.Calls, to.Onion())}
	if m.Allowed {
		c := a.call
		m.Call = &c
	}
	a.mu.Unlock()
	if err := a.sendCall(to, m); err != nil && !errors.Is(err, errAway) {
		a.log.Info("calls not shown", "device", to.Fingerprint(), "err", err)
	}
}

func (a *App) sendCall(to identity.ID, m callMessage) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ch, err := a.node.Open(to, callService, b)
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
	err := a.sendCall(d, callMessage{Do: action, Number: number})
	if errors.Is(err, errAway) {
		return fmt.Errorf("%s is not connected", DeviceName(a.Profile, d))
	}
	return err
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
	case !slices.Contains(callActions, m.Do):
		fmt.Fprint(ch, "that phone cannot do that")
		return
	}
	if m.Do == "dial" {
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
	if err := a.o.Calls(m.Do, m.Number); err != nil {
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
	var was Call
	if old != nil {
		was = old.call
	}
	if was == c {
		return
	}
	a.showCall(from, was, c)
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

// callAway forgets the call of a phone that is no longer connected.
func (a *App) callAway(from identity.ID) {
	for _, l := range a.node.Links() {
		if l.Peer == from {
			return // by another link
		}
	}
	a.mu.Lock()
	p := a.phones[from.Onion()]
	delete(a.phones, from.Onion())
	a.mu.Unlock()
	if p != nil && p.call.Phase != "" {
		a.showCall(from, p.call, Call{})
	}
}
