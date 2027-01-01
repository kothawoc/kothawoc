package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/remote"
)

// controlService lets a device move the pointer of this one, and type. It
// answers with a line, "ok" or why not. Then each line is a remote.Event.
const controlService = "control@personalsync.v1"

// askTime is how long the user has to answer the desktop's question.
const askTime = 2 * time.Minute

// remoteFile has the desktop's permission, for the next time.
const (
	remoteFile = "remote_token"
	screenFile = "screen_token"
)

type remoteTokens struct {
	a    *App
	file string
}

func (t remoteTokens) Load() string {
	b, err := t.a.Profile.ReadSecret(t.file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.a.log.Warn("remote control", "err", err)
	}
	return string(b)
}

func (t remoteTokens) Save(s string) {
	if err := t.a.Profile.WriteSecret(t.file, []byte(s)); err != nil {
		t.a.log.Warn("remote control", "err", err)
	}
}

// allowControl lets a device control this one, or takes that back at once.
func (a *App) allowControl(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	err := a.change(func(r *rules) error { r.Control = listed(r.Control, id, yes); return nil })
	if !yes {
		a.stopControl(id)
	} else if err == nil && a.o.Remote != nil {
		a.askAhead(remoteFile)
	}
	return err
}

func (a *App) mayControl(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.rules.Control, id)
}

// setActive notes whether a device uses the pointer now. Meanwhile the one here
// does not go over to other computers.
func (a *App) setActive(c *controller, by identity.ID, yes bool) {
	a.mu.Lock()
	was := c.active
	c.active = yes
	tell := yes && !was && time.Since(a.lastControl[c.by]) > 10*time.Minute
	if yes != was {
		a.lastControl[c.by] = time.Now()
	}
	a.mu.Unlock()
	if yes == was {
		return
	}
	if yes {
		a.holdSharing()
	}
	if tell && a.o.Notify != nil {
		a.o.Notify(Note{ID: "control", From: a.nameOf(by), Title: "Controls this computer", Text: "The PersonalSync window has a button to stop it."})
	}
	a.changed()
}

func (a *App) beingControlled() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.controlled {
		if c.active {
			return true
		}
	}
	return false
}

// allScreens are those of this computer, as the window knows them.
func (a *App) allScreens() []remote.Screen {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.screens
}

// stopControl ends what a device does here now, or all of them if id is empty.
func (a *App) stopControl(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.controlled {
		if id == "" || c.by == id {
			c.stop()
		}
	}
}

// controller is a device that controls this one, or asks to.
type controller struct {
	by   string
	stop context.CancelFunc
	// active is false while its user has the pointer elsewhere.
	active bool
	// asked says that the user agreed only while the screen is shown.
	asked bool
}

// ended is the last line of a controlled device that does not want any more. If
// it is missing, only the connection was lost.
const ended = "ended"

// errNoHands is known to other devices, which then do not try again.
var errNoHands = errors.New("that device cannot be controlled")

// withSize asks for the size of the screen after "ok".
const withSize = "size"

func (a *App) receiveControl(l *link.Link, ch link.Channel, extra []byte) {
	id := l.Peer.Onion()
	if a.o.Remote == nil {
		fmt.Fprintln(ch, errNoHands)
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	a.mu.Lock()
	var me *controller
	allowed := slices.Contains(a.rules.Control, id) && a.Profile.Trusted(l.Peer)
	ask := !allowed && a.goesOn(id)
	if allowed || ask {
		a.controlled[ch] = &controller{by: id, stop: cancel, asked: ask}
		me = a.controlled[ch]
		allowed = true
	}
	a.mu.Unlock()
	if !allowed {
		fmt.Fprintln(ch, "It is not allowed there yet. On that device, open the menu (three dots) next to this one and switch on \"Let it control this "+map[bool]string{false: "computer", true: "phone"}[a.o.Touch]+"\".")
		return
	}
	defer func() {
		a.mu.Lock()
		delete(a.controlled, ch)
		a.mu.Unlock()
		a.changed()
	}()
	lines := make(chan []byte)
	go func() { // also notices if the other device gives up
		defer cancel()
		in := bufio.NewScanner(ch)
		for in.Scan() {
			select {
			case lines <- slices.Clone(in.Bytes()):
			case <-ctx.Done():
				return
			}
		}
	}()
	if ask && !a.askHands(ctx, l.Peer) {
		fmt.Fprintln(ch, "It was not allowed there, or nobody answered.")
		return
	}
	asking, enough := context.WithTimeout(ctx, askTime)
	d, err := a.o.Remote(asking, remoteTokens{a, remoteFile}, a.allScreens)
	enough()
	if err != nil {
		a.log.Warn("remote control", "device", l.Peer.Fingerprint(), "err", err)
		fmt.Fprintln(ch, clean(err.Error(), 200, false))
		return
	}
	hand := remote.NewHand(d)
	defer hand.Close()
	a.log.Info("remote control starts", "device", l.Peer.Fingerprint())
	defer a.log.Info("remote control ends", "device", l.Peer.Fingerprint())
	a.setActive(me, l.Peer, true)
	if string(extra) == withSize {
		w, h := d.Size()
		fmt.Fprintf(ch, "ok %.0f %.0f\n", w, h)
	} else {
		fmt.Fprintln(ch, "ok")
	}
	defer fmt.Fprintln(ch, ended) // which nobody reads if the connection is lost
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.Done():
			return
		case b := <-lines:
			var e remote.Event
			err := json.Unmarshal(b, &e)
			if !ask && !a.mayControl(id) {
				return
			}
			if err == nil {
				a.setActive(me, l.Peer, !e.Release)
				err = hand.Do(e)
			}
			if err != nil { // never what was typed
				a.log.Info("remote control", "err", err)
			}
		}
	}
}

// controlling is a device that this one controls. It goes on when a link is
// replaced by another, as when a phone leaves the local network.
type controlling struct {
	ctx  context.Context
	stop context.CancelFunc
	mu   sync.Mutex
	todo []remote.Event // nil while nothing can be done there
	wake chan struct{}
	w, h float64 // of the screen there
	away bool    // the pointer has left it
}

const (
	// lateInput is how old input may be. A click must not come as a surprise.
	lateInput = 2 * time.Second
	// controlLost is how long to try again without a connection.
	controlLost = 40 * time.Second
)

var errControlLost = errors.New("the connection was lost")

// Control starts to control a device. It returns when that is possible.
func (a *App) Control(id string) error {
	a.mu.Lock()
	seen := a.watching != nil && a.watching.ID == id && a.watching.shown
	a.mu.Unlock()
	if err := a.trusted(id); err != nil && !seen {
		return err
	}
	to, _ := identity.ParseOnion(id)
	a.EndControl(id)
	c := &controlling{wake: make(chan struct{}, 1)}
	c.ctx, c.stop = context.WithCancel(a.ctx)
	a.mu.Lock()
	a.controls[id] = c // so that the user can give up
	a.mu.Unlock()
	forget := func() {
		c.stop()
		a.mu.Lock()
		if a.controls[id] == c {
			delete(a.controls, id)
		}
		a.mu.Unlock()
		a.changed()
	}
	ch, in, err := a.openControl(c, to)
	if errors.Is(err, errControlLost) { // links are reduced to one after pairing
		ch, in, err = a.openControl(c, to)
	}
	if err != nil {
		forget()
		if errors.Is(err, link.ErrNotLinked) {
			return fmt.Errorf("%s is not connected", a.nameOf(to))
		}
		return err
	}
	c.ready(true)
	a.changed()
	a.wg.Go(func() {
		defer forget()
		for ch != nil {
			over := make(chan struct{})
			go c.send(ch, over)
			s, _ := in.ReadString('\n')
			ch.Close()
			close(over)
			if strings.TrimSpace(s) == ended || c.ctx.Err() != nil {
				return
			}
			a.log.Info("remote control lost its connection", "device", to.Fingerprint())
			ch, in = a.resumeControl(c, to)
		}
	})
	return nil
}

// openControl asks a device to be controlled, and waits for its answer.
func (a *App) openControl(c *controlling, to identity.ID) (link.Channel, *bufio.Reader, error) {
	ch, err := a.node.Open(to, controlService, []byte(withSize))
	if err != nil {
		return nil, nil, err
	}
	context.AfterFunc(c.ctx, func() { ch.Close() })
	late := time.AfterFunc(askTime+screenAsk+10*time.Second, func() { ch.Close() })
	defer late.Stop()
	in := bufio.NewReader(io.LimitReader(ch, 1000))
	s, _ := in.ReadString('\n')
	s = strings.TrimSpace(s)
	var w, h float64
	if n, _ := fmt.Sscanf(s, "ok %f %f", &w, &h); n == 2 {
		c.mu.Lock()
		c.w, c.h = w, h
		c.mu.Unlock()
		s = "ok"
	}
	switch s {
	case "ok":
		return ch, in, nil
	case "", ended:
		err = errControlLost
	default:
		err = errors.New(clean(s, 300, false))
	}
	ch.Close()
	return nil, nil, err
}

// resumeControl goes on over another link. It returns nil if there is none, or
// if the device does not want it.
func (a *App) resumeControl(c *controlling, to identity.ID) (link.Channel, *bufio.Reader) {
	late := time.AfterFunc(lateInput, func() {
		c.ready(false)
		a.changed()
	})
	for lost := time.Now(); time.Since(lost) < controlLost; {
		ch, in, err := a.openControl(c, to)
		if err == nil {
			late.Stop()
			c.back()
			a.changed()
			return ch, in
		}
		if !errors.Is(err, errControlLost) && !errors.Is(err, link.ErrNotLinked) {
			a.log.Info("remote control ends", "err", err)
			break
		}
		select {
		case <-c.ctx.Done():
			late.Stop()
			return nil, nil
		case <-time.After(300 * time.Millisecond):
		}
	}
	late.Stop()
	return nil, nil
}

// ready tells whether input is wanted. What was not sent in time is dropped.
func (c *controlling) ready(yes bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !yes {
		c.todo = nil
	} else if c.todo == nil {
		c.todo = []remote.Event{}
	}
}

// back is ready after the connection was lost. The other device takes a new one
// for being used, so it is told if the pointer is elsewhere.
func (c *controlling) back() {
	c.ready(true)
	c.mu.Lock()
	away := c.away
	c.mu.Unlock()
	if away {
		c.add(remote.Event{Release: true})
	}
}

func (c *controlling) isReady() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.todo != nil
}

// EndControl stops controlling a device.
func (a *App) EndControl(id string) {
	a.mu.Lock()
	c := a.controls[id]
	a.mu.Unlock()
	if c != nil {
		c.stop()
	}
}

// Input passes on what the user does. It returns at once, and keeps the order.
func (a *App) Input(id string, e remote.Event) {
	a.mu.Lock()
	c := a.controls[id]
	a.mu.Unlock()
	if c != nil {
		c.add(e)
	}
}

func (c *controlling) add(e remote.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.away = e.Release
	if c.todo == nil {
		return // not yet
	}
	// On a slow link, movements add up instead of coming late.
	if n := len(c.todo); n > 0 {
		last := &c.todo[n-1]
		if len(e.Place) == 2 && len(last.Place) == 2 {
			last.Place = e.Place
			return
		}
		if len(e.Move) == 2 && len(last.Move) == 2 && math.Hypot(last.Move[0], last.Move[1]) < 2000 {
			last.Move = []float64{last.Move[0] + e.Move[0], last.Move[1] + e.Move[1]}
			return
		}
		if len(e.Scroll) == 2 && len(last.Scroll) == 2 && slices.Equal(e.Mods, last.Mods) {
			last.Scroll = []float64{last.Scroll[0] + e.Scroll[0], last.Scroll[1] + e.Scroll[1]}
			return
		}
	}
	if len(c.todo) > 1000 {
		c.stop() // the link is stuck
		return
	}
	c.todo = append(c.todo, e)
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// send passes on what there is, until the connection is over.
func (c *controlling) send(ch io.Writer, over <-chan struct{}) {
	out := json.NewEncoder(ch)
	for {
		for {
			c.mu.Lock()
			if len(c.todo) == 0 {
				c.mu.Unlock()
				break
			}
			e := c.todo[0]
			c.todo = c.todo[1:]
			c.mu.Unlock()
			if out.Encode(e) != nil {
				c.mu.Lock()
				if c.todo != nil { // for the next connection
					c.todo = slices.Insert(c.todo, 0, e)
				}
				c.mu.Unlock()
				select { // it may have been woken by now
				case c.wake <- struct{}{}:
				default:
				}
				return
			}
		}
		select {
		case <-over:
			return
		case <-c.wake:
		}
	}
}
