package app

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"personalsync/direct"
	"personalsync/identity"
	"personalsync/link"
	"personalsync/person"
	"personalsync/screen"
)

// screenService shows the screen of this device on another one, which opens the
// channel. The answer is a zero byte and then the stream, or why not.
const screenService = "screen@personalsync.v1"

type screenMessage struct {
	// Do is "watch", or "again" to go on after a link was lost or to accept an offer,
	// for which nobody is asked, or "end". The other way round, "offer" says that the screen can
	// be seen now.
	Do string `json:"do"`
}

const (
	screenAsk  = time.Minute // for the user to answer
	screenWait = time.Minute // for a link that was lost
)

// agreedFor is how long a yes of the user lasts without a link, or after an offer.
var agreedFor = screenWait + 10*time.Second

// ScreenUser is a device that sees this screen, wants to, or whose screen is seen.
type ScreenUser struct {
	ID     string `json:"id"` // of the device
	Name   string `json:"name"`
	Friend bool   `json:"friend"`        // not one of the user's own devices
	Way    string `json:"way,omitempty"` // how the picture comes, if it is this device that sees it: "tor", "network", "direct" or "relay"
	Hands  bool   `json:"hands"`         // it uses the mouse and keyboard here too, or wants to; or this device does so there
	Sound  bool   `json:"sound"`         // the same for hearing what plays
}

type screenAsked struct {
	ScreenUser
	answer chan bool
}

// watcher is a device that sees this screen now.
type watcher struct {
	ScreenUser
	stop context.CancelFunc
	src  screen.Source
	done chan struct{} // src is no longer used by it
	// passed says that src belongs to the next one, which goes on with it.
	passed bool
	over   bool // and this that nobody can go on with it
}

// watched is the screen that is seen here.
type watched struct {
	ScreenUser
	ctx   context.Context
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

// nameOf is for messages to the user.
func (a *App) nameOf(d identity.ID) string {
	if u, _, ok := a.screenUser(d); ok {
		return u.Name
	}
	return DeviceName(a.Profile, d)
}

// goesOn says whether a device sees this screen, or may still go on after its link
// was lost, or was offered to see it. a.mu is held.
func (a *App) goesOn(id string) bool {
	since, ok := a.agreed[id]
	return ok && (since.IsZero() || time.Since(since) < agreedFor)
}

// agreeUntil ends what was agreed to, with the mouse and the sound, unless the device
// sees this screen by then. a.mu is held.
func (a *App) agreeUntil(id string, since time.Time) {
	a.agreed[id] = since
	a.wg.Go(func() {
		sleep(a.ctx, agreedFor)
		a.mu.Lock()
		old, ok := a.agreed[id]
		ok = ok && old.Equal(since)
		if ok {
			a.disagree(id)
		}
		a.mu.Unlock()
		if ok {
			a.changed()
		}
	})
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
	if err == nil && yes {
		a.askAhead(screenFile)
	}
	if err == nil && !yes {
		a.stopWatchers(id)
	}
	return err
}

// askAhead lets the desktop ask now, while the user is there, unless it has given
// something to come back with already.
func (a *App) askAhead(file string) {
	t := remoteTokens{a, file}
	if !a.o.DesktopAsks || t.Load() != "" {
		return
	}
	a.soon("ask "+file, func() {
		if t.Load() != "" {
			return
		}
		ctx, stop := context.WithTimeout(a.ctx, askTime)
		defer stop()
		var c io.Closer
		var err error
		if file == screenFile {
			c, err = a.o.Screen(ctx, t)
		} else {
			c, err = a.o.Remote(ctx, t, a.allScreens)
		}
		if err == nil {
			c.Close()
		}
		if a.ctx.Err() != nil || t.Load() != "" {
			return
		}
		a.log.Info("the desktop will ask again", "for", file, "err", err)
		if a.o.Notify != nil {
			a.o.Notify(Note{ID: "ask " + file, Title: "Your desktop will ask each time",
				Text: "Nobody can use that while you are away. To change it, switch the permission off and on again, and let the desktop remember your answer."})
		}
	})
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
	key, title := askKey(u), "Wants to see this screen"
	if u.Hands {
		title = "Wants to use the mouse and keyboard here"
	}
	if u.Sound {
		title = "Wants to hear what plays here"
	}
	a.mu.Lock()
	if a.screenAsks[key] != nil {
		a.mu.Unlock()
		return false // one question at a time
	}
	a.screenAsks[key] = q
	a.mu.Unlock()
	a.changed()
	note := Note{ID: "screen " + key, From: u.Name, Title: title, Text: "Open PersonalSync to answer."}
	if a.o.Notify != nil {
		a.o.Notify(note)
	}
	yes := false
	select {
	case yes = <-q.answer:
	case <-ctx.Done():
	}
	a.mu.Lock()
	delete(a.screenAsks, key)
	a.mu.Unlock()
	if a.o.Notify != nil {
		a.o.Notify(Note{ID: note.ID, Gone: true})
	}
	a.changed()
	return yes
}

// askKey tells questions apart.
func askKey(u ScreenUser) string {
	switch {
	case u.Hands:
		return u.ID + " control"
	case u.Sound:
		return u.ID + " sound"
	}
	return u.ID + " "
}

// answerScreen takes the answer to a question of a kind: "", "control" or "sound".
func (a *App) answerScreen(id, kind string, yes bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := a.screenAsks[id+" "+kind]
	if q == nil {
		return errors.New("that device does not ask any more")
	}
	select {
	case q.answer <- yes:
	default:
	}
	return nil
}

// disagree ends what the user agreed to for a device. a.mu is held.
func (a *App) disagree(id string) {
	delete(a.agreed, id)
	delete(a.hands, id)
	delete(a.screenSound, id)
	if h := a.hearers[id]; h != nil && h.screen {
		h.stop()
	}
	for _, c := range a.controlled {
		if c.by == id && c.asked {
			c.stop()
		}
	}
	if len(a.agreed) == 0 && a.o.ScreenOver != nil {
		a.wg.Go(a.o.ScreenOver)
	}
}

// askHands says whether a device that sees this screen may also use the mouse and
// keyboard. The user agrees to that separately, for as long as it is shown.
func (a *App) askHands(ctx context.Context, d identity.ID) bool {
	return a.askMore(ctx, d, a.hands, func(u *ScreenUser) { u.Hands = true })
}

// askSound does so for hearing what plays here.
func (a *App) askSound(ctx context.Context, d identity.ID) bool {
	return a.askMore(ctx, d, a.screenSound, func(u *ScreenUser) { u.Sound = true })
}

// askMore keeps in may who has a yes already.
func (a *App) askMore(ctx context.Context, d identity.ID, may map[string]bool, set func(*ScreenUser)) bool {
	u, _, ok := a.screenUser(d)
	a.mu.Lock()
	seen, had := a.goesOn(u.ID), may[u.ID]
	a.mu.Unlock()
	if !ok || !seen || had {
		return ok && seen
	}
	set(&u)
	if !a.askScreen(ctx, u) {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.goesOn(u.ID) { // ended meanwhile
		return false
	}
	may[u.ID] = true
	return true
}

// offerScreen lets a device see this screen now, if its user wants to.
func (a *App) offerScreen(id string) error {
	d, err := identity.ParseOnion(id)
	if err != nil {
		return err
	}
	u, _, ok := a.screenUser(d)
	switch {
	case !ok:
		return errors.New("that is neither your device nor that of a friend")
	case a.o.Screen == nil:
		return screen.ErrNone
	}
	a.mu.Lock()
	if a.watchers[id] != nil {
		a.mu.Unlock()
		return fmt.Errorf("%s sees this screen already", u.Name)
	}
	a.disagree(id)
	a.agreeUntil(id, time.Now())
	a.mu.Unlock()
	if err := a.tell(d, screenService, screenMessage{Do: "offer"}); err != nil {
		a.mu.Lock()
		a.disagree(id)
		a.mu.Unlock()
		if errors.Is(err, errAway) {
			return fmt.Errorf("%s is not connected", u.Name)
		}
		if errors.Is(err, link.ErrRefused) {
			return errors.New("that device has an older version, which cannot show screens")
		}
		return err
	}
	return nil
}

// screenOffered takes an offer. It is forgotten after a while, or with yes false.
func (a *App) screenOffered(u ScreenUser, yes bool) {
	a.mu.Lock()
	if yes {
		a.screenOffers[u.ID] = u
	} else {
		delete(a.screenOffers, u.ID)
	}
	a.offerTime[u.ID] = time.Now()
	a.mu.Unlock()
	a.changed()
	n := Note{ID: "screen offer " + u.ID, Gone: true}
	if yes {
		n = Note{ID: n.ID, From: u.Name, Title: "Shows you their screen", Text: "Open PersonalSync to see it."}
		a.wg.Go(func() {
			sleep(a.ctx, screenWait)
			a.mu.Lock()
			old := time.Since(a.offerTime[u.ID]) >= screenWait
			_, there := a.screenOffers[u.ID]
			a.mu.Unlock()
			if old && there {
				a.screenOffered(u, false)
			}
		})
	}
	if a.o.Notify != nil {
		a.o.Notify(n)
	}
}

// stopWatchers ends that a device sees this screen, or all if id is empty.
func (a *App) stopWatchers(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for x := range a.agreed {
		if id == "" || x == id {
			a.disagree(x)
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
	if json.Unmarshal(extra, &m) != nil || !known {
		fmt.Fprint(ch, "not understood")
		return
	}
	a.mu.Lock()
	always := !u.Friend && slices.Contains(a.rules.Screen, u.ID)
	mayAsk := !u.Friend || slices.Contains(a.rules.ScreenAsk, friend.String())
	agreed := a.goesOn(u.ID)
	if since := a.agreed[u.ID]; agreed && m.Do == "again" && !since.IsZero() {
		a.agreeUntil(u.ID, time.Now()) // it may take a while to open the screen
	}
	a.mu.Unlock()
	switch {
	case m.Do == "offer":
		if a.o.Expand == nil || a.o.ShowScreen == nil {
			fmt.Fprint(ch, "that device cannot show the screens of others")
			return
		}
		a.screenOffered(u, true)
		fmt.Fprint(ch, "ok")
		return
	case m.Do == "end":
		a.mu.Lock()
		a.disagree(u.ID)
		w := a.watchers[u.ID]
		a.mu.Unlock()
		if w != nil {
			w.stop()
		}
		fmt.Fprint(ch, "ok")
		return
	case m.Do != "watch" && m.Do != "again":
		fmt.Fprint(ch, "not understood")
		return
	case !always && !mayAsk && m.Do != "again":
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
	a.mu.Lock()
	// It may have been taken back meanwhile.
	still := !always || slices.Contains(a.rules.Screen, u.ID)
	if _, ok := a.agreed[u.ID]; m.Do == "again" && !ok {
		still = false
	}
	if m.Do == "watch" && u.Friend && !slices.Contains(a.rules.ScreenAsk, friend.String()) {
		still = false
	}
	if !still {
		a.mu.Unlock()
		src.Close()
		return
	}
	a.agreed[u.ID] = time.Time{}
	a.mu.Unlock()
	if a.o.Notify != nil && m.Do == "watch" {
		a.o.Notify(Note{ID: "screen " + u.ID, From: u.Name, Title: "Sees this screen now", Text: "The PersonalSync window has a button to stop it."})
	}
	if _, err = ch.Write([]byte{0}); err != nil {
		src.Close()
		return
	}
	a.showTo(ctx, stop, u, l, in, src, false)
}

// showTo sends the screen over c, until ctx is done or it ends. Without src, it goes
// on with that of the watcher before. direct says that c is not part of the link.
func (a *App) showTo(ctx context.Context, stop context.CancelFunc, u ScreenUser, l *link.Link, c io.ReadWriteCloser, src screen.Source, direct bool) {
	w := &watcher{ScreenUser: u, stop: stop, src: src, done: make(chan struct{})}
	a.mu.Lock()
	old := a.watchers[u.ID]
	_, ok := a.agreed[u.ID]
	if ok && src == nil {
		ok = old != nil && !old.over
	}
	if !ok {
		a.mu.Unlock()
		c.Close()
		if src != nil {
			src.Close()
		}
		return
	}
	if old != nil {
		old.passed = src == nil
		old.stop()
	}
	a.watchers[u.ID] = w
	a.mu.Unlock()
	if src == nil {
		<-old.done
		w.src = old.src
	}
	a.changed()
	a.log.Info("shows its screen", "device", l.Peer.Fingerprint(), "direct", direct)
	e := a.o.Compress()
	err := screen.Send(ctx, c, w.src, e)
	e.Close()
	a.log.Info("screen no longer shown", "device", l.Peer.Fingerprint(), "err", err)
	a.mu.Lock()
	passed := w.passed
	w.over = !passed
	close(w.done)
	a.mu.Unlock()
	if !passed {
		w.src.Close()
	}
	a.mu.Lock()
	if a.watchers[u.ID] == w {
		delete(a.watchers, u.ID)
		if _, ok := a.agreed[u.ID]; ok {
			// Both ends of a lost link do not notice at the same time. What was
			// agreed may end meanwhile, and must not come back.
			since := time.Now()
			a.agreeUntil(u.ID, since)
			a.mu.Unlock()
			lostNow := direct // then it may go on over the link
			select {
			case <-l.Done():
				lostNow = true
			case <-time.After(time.Second):
			}
			a.mu.Lock()
			if !lostNow && a.agreed[u.ID].Equal(since) {
				a.disagree(u.ID)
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
	_, offered := a.screenOffers[id]
	a.mu.Unlock()
	if loop {
		return errors.New("that device sees the screen of this one already")
	}
	a.stopWatching("")
	if offered {
		a.screenOffered(u, false)
	}
	ctx, stop := context.WithCancel(a.ctx)
	u.Way = "tor"
	if !a.overTor(d) {
		u.Way = "network"
	}
	w := &watched{ScreenUser: u, ctx: ctx, stop: stop}
	a.mu.Lock()
	a.watching = w
	a.mu.Unlock()
	begun := make(chan error, 1)
	a.wg.Go(func() {
		defer stop()
		do, lost, any := "watch", time.Time{}, false
		if offered {
			do = "again"
		}
		for {
			err := a.watchOnce(ctx, d, do, func() {
				do, lost, any = "again", time.Time{}, true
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
			if !any || ctx.Err() != nil || errors.As(err, &no) || time.Since(lost) > screenWait {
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
		if u.Friend {
			a.EndControl(id)
		}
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
	if !a.wantsDirect(d) {
		return screen.Receive(ctx, ch, x, a.o.ShowScreen)
	}
	// Meanwhile a direct path is looked for. If there is one, it takes over.
	tor, enough := context.WithCancel(ctx)
	defer enough()
	path := make(chan *direct.Stream, 1)
	go func() {
		p, err := a.askDirect(tor, d)
		if err != nil {
			a.log.Info("no direct path for the screen", "device", d.Fingerprint(), "err", err)
			a.mu.Lock()
			a.noDirect[d.Onion()] = time.Now()
			a.mu.Unlock()
		}
		path <- p
	}()
	err = screen.Receive(tor, ch, x, a.o.ShowScreen)
	// The other side ends this once it goes on over the path, which may be known there first.
	var p *direct.Stream
	select {
	case p = <-path:
	case <-time.After(2 * time.Second):
		enough()
		p = <-path
	}
	if p == nil {
		return err
	}
	if ctx.Err() != nil {
		p.Close()
		return ctx.Err()
	}
	a.log.Info("sees the screen directly", "device", d.Fingerprint(), "way", p.Way())
	a.setWay(d.Onion(), p.Way())
	defer a.setWay(d.Onion(), "tor")
	y, err := a.o.Expand()
	if err != nil {
		p.Close()
		return refused(err.Error())
	}
	defer y.Close()
	start := time.Now()
	defer context.AfterFunc(ctx, func() { p.Close() })()
	err = screen.Receive(ctx, p, y, a.o.ShowScreen)
	if ctx.Err() != nil && a.ctx.Err() == nil {
		// Otherwise it would look like a lost path there.
		if err := a.tell(d, screenService, screenMessage{Do: "end"}); err != nil {
			a.log.Info("cannot tell that the screen is no longer seen", "err", err)
		}
	}
	if ctx.Err() == nil && time.Since(start) < time.Minute { // it does not work well
		a.mu.Lock()
		a.noDirect[d.Onion()] = time.Now()
		a.mu.Unlock()
	}
	return err
}

// hearScreen plays the sound of the device whose screen is seen, or ends that. It
// ends with the screen.
func (a *App) hearScreen(id string, yes bool) error {
	if !yes {
		a.stopHeard(id)
		return nil
	}
	a.mu.Lock()
	w := a.watching
	a.mu.Unlock()
	if w == nil || w.ID != id {
		return errors.New("its screen is not seen now")
	}
	d, err := identity.ParseOnion(id)
	if err != nil {
		return err
	}
	return a.playSound(w.ctx, d)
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
	s.DesktopAsks = a.o.DesktopAsks
	s.HasScreen, s.CanWatch = a.o.Screen != nil, a.o.Expand != nil && a.o.ShowScreen != nil
	s.Direct = a.direct
	s.Direct.Password = "" // nobody needs to see it
	s.ScreenAsks, s.Watchers = []ScreenUser{}, []ScreenUser{}
	for _, q := range a.screenAsks {
		s.ScreenAsks = append(s.ScreenAsks, q.ScreenUser)
	}
	for _, w := range a.watchers {
		u := w.ScreenUser
		for _, c := range a.controlled {
			u.Hands = u.Hands || c.by == u.ID && c.active
		}
		u.Sound = a.hearers[u.ID] != nil
		s.Watchers = append(s.Watchers, u)
	}
	s.ScreenOffers = slices.AppendSeq([]ScreenUser{}, maps.Values(a.screenOffers))
	for _, l := range [][]ScreenUser{s.ScreenAsks, s.Watchers, s.ScreenOffers} {
		slices.SortFunc(l, func(x, y ScreenUser) int {
			return cmp.Or(cmp.Compare(x.ID, y.ID), cmp.Compare(askKey(x), askKey(y)))
		})
	}
	if w := a.watching; w != nil && w.shown {
		u := w.ScreenUser
		u.Hands = a.controls[u.ID] != nil && a.controls[u.ID].isReady()
		u.Sound = a.heard != nil && a.heard.from.Onion() == u.ID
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
