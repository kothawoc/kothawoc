package app

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/person"
	"personalsync/screen"
)

// screenService shows the screen of this device on another one, which opens the
// channel. The answer is a zero byte and then the stream, or why not.
const screenService = "screen@personalsync.v1"

type screenMessage struct {
	// Do is "watch", or "again" to go on after a link was lost, for which nobody is
	// asked.
	Do string `json:"do"`
}

const (
	screenAsk  = time.Minute // for the user to answer
	screenWait = time.Minute // for a link that was lost
)

// ScreenUser is a device that sees this screen, wants to, or whose screen is seen.
type ScreenUser struct {
	ID     string `json:"id"` // of the device
	Name   string `json:"name"`
	Friend bool   `json:"friend"` // not one of the user's own devices
}

type screenAsked struct {
	ScreenUser
	answer chan bool
}

// watcher is a device that sees this screen now.
type watcher struct {
	ScreenUser
	stop context.CancelFunc
}

// watched is the screen that is seen here.
type watched struct {
	ScreenUser
	stop  context.CancelFunc
	shown bool
}

// screenUser says who has a device. ok is false for strangers.
func (a *App) screenUser(d identity.ID) (u ScreenUser, friend person.ID, ok bool) {
	if a.Profile.Trusted(d) {
		return ScreenUser{ID: d.Onion(), Name: DeviceName(a.Profile, d)}, friend, true
	}
	if friend, ok = a.friendOf(d); ok {
		return ScreenUser{ID: d.Onion(), Name: a.personName(friend), Friend: true}, friend, true
	}
	return u, friend, false
}

// allowScreen lets one of the user's own devices see this screen at any time, also
// when nobody is there to agree.
func (a *App) allowScreen(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if a.o.Screen == nil && yes {
		return screen.ErrNone
	}
	err := a.change(func(r *rules) error { r.Screen = listed(r.Screen, id, yes); return nil })
	if err == nil && !yes {
		a.stopWatchers(id)
	}
	return err
}

// allowScreenAsk lets a friend ask to see this screen. They still have to ask each
// time.
func (a *App) allowScreenAsk(id person.ID, yes bool) error {
	err := a.change(func(r *rules) error { r.ScreenAsk = listed(r.ScreenAsk, id.String(), yes); return nil })
	if err == nil && !yes {
		for d := range a.persons.Get(id).Statements {
			a.stopWatchers(d.Onion())
		}
	}
	return err
}

// askScreen asks the user. It is no if they do not answer, or ctx ends.
func (a *App) askScreen(ctx context.Context, u ScreenUser) bool {
	ctx, cancel := context.WithTimeout(ctx, screenAsk)
	defer cancel()
	q := &screenAsked{u, make(chan bool, 1)}
	a.mu.Lock()
	if a.screenAsks[u.ID] != nil {
		a.mu.Unlock()
		return false // one question at a time
	}
	a.screenAsks[u.ID] = q
	a.mu.Unlock()
	a.changed()
	note := Note{ID: "screen " + u.ID, From: u.Name, Title: "Wants to see this screen", Text: "Open PersonalSync to answer."}
	if a.o.Notify != nil {
		a.o.Notify(note)
	}
	yes := false
	select {
	case yes = <-q.answer:
	case <-ctx.Done():
	}
	a.mu.Lock()
	delete(a.screenAsks, u.ID)
	a.mu.Unlock()
	if a.o.Notify != nil {
		a.o.Notify(Note{ID: note.ID, Gone: true})
	}
	a.changed()
	return yes
}

func (a *App) answerScreen(id string, yes bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := a.screenAsks[id]
	if q == nil {
		return errors.New("that device does not ask any more")
	}
	select {
	case q.answer <- yes:
	default:
	}
	return nil
}

// stopWatchers ends that a device sees this screen, or all if id is empty.
func (a *App) stopWatchers(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for x := range a.agreed {
		if id == "" || x == id {
			delete(a.agreed, x)
		}
	}
	for x, w := range a.watchers {
		if id == "" || x == id {
			w.stop()
		}
	}
}

// peeked notices that the other side hangs up while it has nothing to say. What it
// says is kept for Read.
type peeked struct {
	link.Channel
	r    *bufio.Reader
	done chan struct{}
}

func peek(ch link.Channel, gone func()) *peeked {
	p := &peeked{ch, bufio.NewReader(ch), make(chan struct{})}
	go func() {
		defer close(p.done)
		if _, err := p.r.Peek(1); err != nil {
			gone()
		}
	}()
	return p
}

func (p *peeked) Read(b []byte) (int, error) {
	<-p.done
	return p.r.Read(b)
}

func (a *App) receiveScreen(l *link.Link, ch link.Channel, extra []byte) {
	var m screenMessage
	u, friend, known := a.screenUser(l.Peer)
	if json.Unmarshal(extra, &m) != nil || m.Do != "watch" && m.Do != "again" || !known {
		fmt.Fprint(ch, "not understood")
		return
	}
	a.mu.Lock()
	always := !u.Friend && slices.Contains(a.rules.Screen, u.ID)
	mayAsk := !u.Friend || slices.Contains(a.rules.ScreenAsk, friend.String())
	lost, agreed := a.agreed[u.ID]
	agreed = agreed && (lost.IsZero() || time.Since(lost) < screenWait+10*time.Second)
	a.mu.Unlock()
	switch {
	case !always && !mayAsk:
		fmt.Fprint(ch, "It is not allowed there. That can be changed there, on the page about you.")
		return
	case a.o.Screen == nil:
		fmt.Fprint(ch, screen.ErrNone)
		return
	case m.Do == "again" && !agreed:
		fmt.Fprint(ch, "it has ended there")
		return
	}
	ctx, stop := context.WithCancel(a.ctx)
	defer stop()
	in := peek(ch, stop)
	if m.Do == "watch" && !always && !a.askScreen(ctx, u) {
		fmt.Fprint(ch, "It was not allowed there, or nobody answered.")
		return
	}
	asking, enough := context.WithTimeout(ctx, askTime)
	src, err := a.o.Screen(asking, remoteTokens{a, screenFile})
	enough()
	if err != nil {
		a.log.Warn("cannot show the screen", "err", err)
		fmt.Fprint(ch, clean(err.Error(), 200, false))
		return
	}
	defer src.Close()
	w := &watcher{u, stop}
	a.mu.Lock()
	// It may have been taken back meanwhile.
	if always && !slices.Contains(a.rules.Screen, u.ID) {
		a.mu.Unlock()
		return
	}
	if old := a.watchers[u.ID]; old != nil {
		old.stop()
	}
	a.watchers[u.ID] = w
	a.agreed[u.ID] = time.Time{}
	a.mu.Unlock()
	a.changed()
	if a.o.Notify != nil && m.Do == "watch" {
		a.o.Notify(Note{ID: "screen " + u.ID, From: u.Name, Title: "Sees this screen now", Text: "The PersonalSync window has a button to stop it."})
	}
	a.log.Info("shows its screen", "device", l.Peer.Fingerprint())
	if _, err = ch.Write([]byte{0}); err == nil {
		e := a.o.Compress()
		err = screen.Send(ctx, in, src, e)
		e.Close()
	}
	a.log.Info("screen no longer shown", "device", l.Peer.Fingerprint(), "err", err)
	a.mu.Lock()
	if a.watchers[u.ID] == w {
		delete(a.watchers, u.ID)
		if _, ok := a.agreed[u.ID]; ok {
			// Both ends of a lost link do not notice at the same time.
			lostNow := false
			a.mu.Unlock()
			select {
			case <-l.Done():
				lostNow = true
			case <-time.After(time.Second):
			}
			a.mu.Lock()
			if a.watchers[u.ID] == nil {
				if lostNow {
					a.agreed[u.ID] = time.Now()
				} else {
					delete(a.agreed, u.ID)
				}
			}
		}
	}
	a.mu.Unlock()
	a.changed()
}

// Watch shows the screen of another device here. It returns once that has begun,
// which may need somebody to agree there. It goes on after a link was lost.
func (a *App) Watch(id string) error {
	d, err := identity.ParseOnion(id)
	if err != nil {
		return err
	}
	u, _, ok := a.screenUser(d)
	switch {
	case !ok:
		return errors.New("that is neither your device nor that of a friend")
	case a.o.Expand == nil || a.o.ShowScreen == nil:
		return errors.New("this device cannot show the screens of others")
	}
	a.mu.Lock()
	loop := a.watchers[id] != nil
	a.mu.Unlock()
	if loop {
		return errors.New("that device sees the screen of this one already")
	}
	a.stopWatching("")
	ctx, stop := context.WithCancel(a.ctx)
	w := &watched{ScreenUser: u, stop: stop}
	a.mu.Lock()
	a.watching = w
	a.mu.Unlock()
	begun := make(chan error, 1)
	a.wg.Go(func() {
		defer stop()
		do, lost := "watch", time.Time{}
		for {
			err := a.watchOnce(ctx, d, do, func() {
				do, lost = "again", time.Time{}
				a.mu.Lock()
				w.shown = true
				a.mu.Unlock()
				a.changed()
				select {
				case begun <- nil:
				default:
				}
			})
			var no refused
			if lost.IsZero() {
				lost = time.Now()
			}
			if do == "watch" || ctx.Err() != nil || errors.As(err, &no) || time.Since(lost) > screenWait {
				select {
				case begun <- cmp.Or(err, errAway):
				default:
				}
				a.log.Info("no longer shows a screen", "device", d.Fingerprint(), "err", err)
				break
			}
			if !sleep(ctx, time.Second) {
				break
			}
		}
		a.mu.Lock()
		if a.watching == w {
			a.watching = nil
		}
		a.mu.Unlock()
		a.changed()
	})
	if err := <-begun; errors.Is(err, errAway) {
		return fmt.Errorf("%s is not connected", u.Name)
	} else {
		return err
	}
}

func (a *App) watchOnce(ctx context.Context, d identity.ID, do string, begun func()) error {
	b, _ := json.Marshal(screenMessage{Do: do})
	ch, err := a.node.Open(d, screenService, b)
	if errors.Is(err, link.ErrNotLinked) {
		return errAway
	}
	if errors.Is(err, link.ErrRefused) {
		return refused("that device has an older version, which cannot show its screen")
	}
	if err != nil {
		return err
	}
	defer ch.Close()
	defer context.AfterFunc(ctx, func() { ch.Close() })()
	wait := time.AfterFunc(askTime+screenAsk, func() { ch.Close() }) // both the user and the desktop may be asked
	first := make([]byte, 1)
	_, err = io.ReadFull(ch, first)
	wait.Stop()
	if err != nil {
		return err
	}
	if first[0] != 0 {
		rest, _ := io.ReadAll(io.LimitReader(ch, 300))
		return refused(clean(string(first)+string(rest), 200, false))
	}
	x, err := a.o.Expand()
	if err != nil {
		return refused(err.Error())
	}
	defer x.Close()
	begun()
	return screen.Receive(ctx, ch, x, a.o.ShowScreen)
}

// stopWatching ends that a screen is seen here, or any if id is empty.
func (a *App) stopWatching(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if w := a.watching; w != nil && (id == "" || w.ID == id) {
		w.stop()
	}
}

// screenState adds this to s. a.mu is held.
func (a *App) screenState(s *State) {
	s.HasScreen, s.CanWatch = a.o.Screen != nil, a.o.Expand != nil && a.o.ShowScreen != nil
	s.ScreenAsks, s.Watchers = []ScreenUser{}, []ScreenUser{}
	for _, q := range a.screenAsks {
		s.ScreenAsks = append(s.ScreenAsks, q.ScreenUser)
	}
	for _, w := range a.watchers {
		s.Watchers = append(s.Watchers, w.ScreenUser)
	}
	for _, l := range [][]ScreenUser{s.ScreenAsks, s.Watchers} {
		slices.SortFunc(l, func(x, y ScreenUser) int { return cmp.Compare(x.ID, y.ID) })
	}
	if w := a.watching; w != nil && w.shown {
		u := w.ScreenUser
		s.Watching = &u
	}
	for i := range s.Devices {
		s.Devices[i].MayScreen = slices.Contains(a.rules.Screen, s.Devices[i].ID)
		s.Devices[i].HasScreen = a.statuses[s.Devices[i].ID].Screen
	}
	for i := range s.People {
		s.People[i].MayAskScreen = slices.Contains(a.rules.ScreenAsk, s.People[i].ID)
	}
}
