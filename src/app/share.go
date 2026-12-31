package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"personalsync/identity"
	"personalsync/remote"
)

// Sharing the mouse and keyboard: when the pointer is pushed over an edge of the
// screen, it goes to the computer that is said to be there. That one is
// controlled in the same way as with a phone, and has to allow it.

const (
	// shareStart is how long the pointer waits for the other computer.
	shareStart = 3 * time.Second
	// shareIdle is how long the other computer stays ready afterwards.
	shareIdle = 5 * time.Minute
	// shareQuiet is how long the user is not told the same again: the pointer
	// often touches an edge by chance.
	shareQuiet = 10 * time.Minute
)

// setBeside tells where the screen of a device is. An empty side ends sharing.
func (a *App) setBeside(id, side string) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if side != "" && !remote.IsSide(side) {
		return errors.New("the side is left, right, above or below")
	}
	if side != "" && a.o.Capture == nil {
		return remote.ErrNoCapture
	}
	return a.change(func(r *rules) error {
		maps.DeleteFunc(r.Beside, func(other, s string) bool { return other == id || s == side })
		if side != "" {
			if r.Beside == nil {
				r.Beside = map[string]string{}
			}
			r.Beside[id] = side
		}
		a.shareAgain, a.shareProblem = true, ""
		return nil
	})
}

// besideNow has the devices to go to that are connected, by side.
func (a *App) besideNow() map[string]string {
	linked := map[string]bool{}
	for _, l := range a.node.Links() {
		linked[l.Peer.Onion()] = true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	m := map[string]string{}
	for id, side := range a.rules.Beside {
		if linked[id] {
			m[side] = id
		}
	}
	return m
}

// holdSharing keeps the pointer here from now on, as another device moves it.
func (a *App) holdSharing() {
	if a.o.Capture == nil {
		return
	}
	done := make(chan struct{})
	late := time.After(time.Second)
	select {
	case a.shareHold <- done:
	case <-late:
		return
	case <-a.ctx.Done():
		return
	}
	select {
	case <-done:
	case <-late:
	}
}

// visit is the pointer on another computer.
type visit struct {
	id, side string
	at       float64 // where it left
	since    time.Time
	c        *controlling // nil until that computer is ready
	x, y     float64      // where it should be there
	w, h     float64
	buttons  map[string]bool
	early    [2]float64 // how far it was moved until then
}

type captureResult struct {
	c   remote.Capture
	err error
}

type controlResult struct {
	id  string
	err error
}

// share runs as long as the application.
func (a *App) share() {
	var (
		desk     remote.Capture
		opening  chan captureResult
		given    bool // up, until the user wants another try
		watched  []string
		beside   map[string]string
		v        *visit
		starting = map[string]bool{}
		started  = make(chan controlResult)
		ours     = map[string]*controlling{} // which this has started
		used     = map[string]time.Time{}
		told     = map[string]time.Time{}
	)
	defer func() {
		if desk != nil {
			desk.Close()
		}
	}()
	problem := func(err error) {
		given = true
		a.log.Warn("sharing the mouse", "err", err)
		a.mu.Lock()
		a.shareProblem = err.Error()
		a.mu.Unlock()
		a.changed()
	}
	drop := func(err error) {
		desk.Close()
		desk, watched = nil, nil
		problem(err)
	}
	// home brings the pointer back.
	home := func(at float64) {
		if v == nil {
			return
		}
		if v.c != nil {
			a.Input(v.id, remote.Event{Release: true})
		}
		used[v.id] = time.Now()
		v = nil
		if desk != nil {
			if err := desk.Release(at); err != nil {
				a.log.Warn("sharing the mouse", "err", err)
			}
		}
	}
	tell := func(id, text string) {
		if text == errNoHands.Error() {
			// Such as a phone. It never will, so the edge is given back.
			a.wg.Go(func() {
				if err := a.setBeside(id, ""); err != nil {
					a.log.Warn("sharing the mouse", "err", err)
				}
			})
			text = "It cannot be controlled, so this was switched off."
		} else {
			if t, ok := told[id+text]; ok && time.Since(t) < shareQuiet {
				return
			}
			told[id+text] = time.Now()
			text += " To switch this off, press Stop next to that device in PersonalSync."
		}
		if to, err := identity.ParseOnion(id); err == nil && a.o.Notify != nil {
			a.o.Notify(Note{ID: "share", From: DeviceName(a.Profile, to), Title: "The mouse cannot go there", Text: text})
		}
	}
	arrive := func() {
		a.mu.Lock()
		c := a.controls[v.id]
		a.mu.Unlock()
		if c == nil || !c.isReady() {
			home(v.at)
			return
		}
		v.c, ours[v.id] = c, c
		c.mu.Lock()
		v.w, v.h = c.w, c.h
		c.mu.Unlock()
		if v.w < 100 || v.h < 100 {
			v.w, v.h = 1920, 1080
		}
		const in = 12 // points from the edge
		switch v.x, v.y = v.at*(v.w-1), v.at*(v.h-1); v.side {
		case remote.SideRight:
			v.x = in
		case remote.SideLeft:
			v.x = v.w - 1 - in
		case remote.SideBelow:
			v.y = in
		case remote.SideAbove:
			v.y = v.h - 1 - in
		}
		if at, back := v.follow(remote.Event{Move: v.early[:]}); back {
			home(at)
			return
		}
		a.Input(v.id, remote.Event{Place: []float64{v.x / (v.w - 1), v.y / (v.h - 1)}})
	}
	// A key that is held repeats. Computers do that themselves.
	var held remote.Event
	again := time.NewTimer(time.Hour)
	defer again.Stop()
	repeats := func(e remote.Event) {
		switch {
		case e.Code == 0:
		case e.Down && !remote.Modifier(e.Code) && !e.Dead && a.isTouch(v.id):
			held = e
			held.Again = true
			again.Reset(500 * time.Millisecond)
		case e.Down || e.Code == held.Code:
			held = remote.Event{}
		}
	}
	tick := time.NewTicker(500 * time.Millisecond)
	tick.Stop()
	idle := time.NewTicker(time.Minute)
	defer idle.Stop()
	for {
		a.mu.Lock()
		if a.shareAgain {
			a.shareAgain, given = false, false
			clear(told)
		}
		a.mu.Unlock()
		beside = a.besideNow()
		if a.beingControlled() {
			beside = nil
		}
		sides := slices.Sorted(maps.Keys(beside))
		if v != nil && beside[v.side] != v.id {
			home(v.at)
		}
		if desk == nil && opening == nil && !given && len(sides) > 0 {
			opening = make(chan captureResult, 1)
			a.wg.Go(func() {
				ctx, cancel := context.WithTimeout(a.ctx, askTime)
				defer cancel()
				c, err := a.o.Capture(ctx)
				opening <- captureResult{c, err}
			})
		}
		if desk != nil && v == nil && !slices.Equal(sides, watched) {
			ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
			err := desk.Watch(ctx, sides)
			cancel()
			if err != nil && a.ctx.Err() == nil {
				drop(err)
				continue
			}
			watched = sides
		}
		var events <-chan remote.Captured
		var over <-chan struct{}
		if desk != nil {
			events, over = desk.Events(), desk.Done()
		}
		select {
		case <-a.ctx.Done():
			home(.5)
			if opening != nil {
				if r := <-opening; r.c != nil {
					r.c.Close()
				}
			}
			return
		case <-a.shareWake:
		case done := <-a.shareHold:
			home(.5)
			if desk != nil && len(watched) > 0 {
				ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
				desk.Watch(ctx, nil)
				cancel()
				watched = nil
			}
			close(done)
		case r := <-opening:
			opening = nil
			if r.err != nil {
				problem(r.err)
			} else {
				desk, watched = r.c, nil
			}
		case <-over:
			home(.5)
			drop(errors.New("the desktop has ended it"))
		case r := <-started:
			delete(starting, r.id)
			switch {
			case v != nil && v.id == r.id && v.c == nil && r.err == nil:
				arrive()
			case v != nil && v.id == r.id && r.err != nil:
				home(v.at)
				tell(r.id, r.err.Error())
			case r.err != nil:
				tell(r.id, r.err.Error())
			default:
				a.mu.Lock()
				ours[r.id] = a.controls[r.id]
				a.mu.Unlock()
				a.Input(r.id, remote.Event{Release: true})
				used[r.id] = time.Now()
			}
		case e := <-events:
			switch {
			case e.Side != "":
				id := beside[e.Side]
				held = remote.Event{}
				v = &visit{id: id, side: e.Side, at: e.At, since: time.Now(), buttons: map[string]bool{}}
				tick.Reset(500 * time.Millisecond)
				a.mu.Lock()
				c := a.controls[id]
				a.mu.Unlock()
				switch {
				case id == "":
					home(e.At)
				case c != nil && c.isReady():
					arrive()
				case starting[id]: // it is probably asking its user
					home(e.At)
				default:
					starting[id] = true
					a.wg.Go(func() {
						r := controlResult{id, a.Control(id)}
						select {
						case started <- r:
						case <-a.ctx.Done():
						}
					})
				}
			case e.Back:
				home(.5)
			case v != nil && v.c != nil:
				if at, back := v.follow(e.Event); back {
					home(at)
				} else {
					a.Input(v.id, e.Event)
					repeats(e.Event)
				}
			case v != nil && len(e.Event.Move) == 2:
				v.early[0] += e.Event.Move[0]
				v.early[1] += e.Event.Move[1]
			}
		case <-again.C:
			if v == nil || v.c == nil || held.Code == 0 {
				held = remote.Event{}
				break
			}
			a.Input(v.id, held)
			again.Reset(50 * time.Millisecond)
		case <-tick.C:
			switch {
			case v == nil:
				tick.Stop()
			case v.c != nil && !v.c.isReady() || v.c != nil && v.c.ctx.Err() != nil:
				id := v.id
				home(v.at)
				tell(id, "The connection was lost.")
			case v.c == nil && time.Since(v.since) > shareStart:
				id := v.id
				home(v.at)
				tell(id, "It does not answer yet. It may be asking whether to allow this.")
			}
		case <-idle.C:
			for id, c := range ours {
				if (v == nil || v.id != id) && time.Since(used[id]) > shareIdle {
					c.stop()
					delete(ours, id)
				}
			}
		}
	}
}

func (a *App) isTouch(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statuses[id].Touch
}

// follow keeps account of where the pointer is on the other computer. It tells
// whether it comes back, and where along the edge.
func (v *visit) follow(e remote.Event) (at float64, back bool) {
	if e.Button != "" {
		if e.Down {
			v.buttons[e.Button] = true
		} else {
			delete(v.buttons, e.Button)
		}
	}
	if len(e.Move) != 2 {
		return 0, false
	}
	x, y := v.x+e.Move[0], v.y+e.Move[1]
	v.x, v.y = min(v.w-1, max(0, x)), min(v.h-1, max(0, y))
	if len(v.buttons) > 0 { // something is dragged
		return 0, false
	}
	switch v.side {
	case remote.SideRight:
		return v.y / (v.h - 1), x < 0
	case remote.SideLeft:
		return v.y / (v.h - 1), x > v.w-1
	case remote.SideBelow:
		return v.x / (v.w - 1), y < 0
	case remote.SideAbove:
		return v.x / (v.w - 1), y > v.h-1
	}
	panic(fmt.Sprintf("side %q", v.side))
}
