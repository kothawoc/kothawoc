package app

import (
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
	"personalsync/sound"
)

// soundService carries the sound of this device to another one. The one that
// plays it opens the channel. The other may ask it to do so.
const soundService = "sound@personalsync.v1"

type soundMessage struct {
	Do string `json:"do"` // "listen" or "offer"
}

const (
	lanDelay  = 120 * time.Millisecond
	torDelay  = time.Second
	soundWait = time.Minute // for a link that was lost
)

// givenFor is how long a device may come back to sound that it was given.
var givenFor = soundWait + 10*time.Second

// heard is the sound of another device that plays here.
type heard struct {
	from identity.ID
	stop context.CancelFunc
}

// hearer is a device that plays the sound of this one.
type hearer struct {
	stop   context.CancelFunc
	screen bool // only as long as it sees the screen
}

// allowSound lets a device play the sound of this one whenever it wants.
func (a *App) allowSound(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if (a.o.Record == nil || a.o.RecordAsks) && yes {
		return errors.New("this device cannot give its sound to others")
	}
	err := a.change(func(r *rules) error { r.Sound = listed(r.Sound, id, yes); return nil })
	if err == nil && !yes {
		a.stopHearer(id)
	}
	return err
}

func (a *App) stopHearer(id string) bool {
	a.mu.Lock()
	h := a.hearers[id]
	delete(a.offered, id)
	a.mu.Unlock()
	if h != nil {
		h.stop()
	}
	a.recordOver()
	return h != nil
}

// recordOver ends what Android has allowed, if the sound goes to nobody now and
// is not wanted again.
func (a *App) recordOver() {
	a.mu.Lock()
	over := len(a.offered) == 0
	a.mu.Unlock()
	if over && a.o.RecordOver != nil {
		a.o.RecordOver()
	}
}

// offerLost forgets what was given to a device if it does not come back. a.mu is held.
func (a *App) offerLost(id string) {
	if _, ok := a.offered[id]; !ok {
		return
	}
	since := time.Now()
	a.offered[id] = since
	a.wg.Go(func() {
		sleep(a.ctx, givenFor)
		a.mu.Lock()
		old := a.hearers[id] == nil && a.offered[id].Equal(since)
		if old {
			delete(a.offered, id)
		}
		a.mu.Unlock()
		if old {
			a.recordOver()
		}
	})
}

func (a *App) stopHeard(id string) bool {
	a.mu.Lock()
	h := a.heard
	a.mu.Unlock()
	if h == nil || id != "" && h.from.Onion() != id {
		return false
	}
	h.stop()
	return true
}

// giveSound makes another device play the sound of this one.
func (a *App) giveSound(id string) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if a.o.Record == nil {
		return errors.New("this device cannot give its sound to others")
	}
	a.mu.Lock()
	a.offered[id] = time.Now()
	a.mu.Unlock()
	d, _ := identity.ParseOnion(id)
	err := a.named(d, a.tell(d, soundService, soundMessage{Do: "offer"}))
	if err != nil {
		a.mu.Lock()
		delete(a.offered, id)
		a.mu.Unlock()
		a.recordOver()
	}
	return err
}

// playSound plays the sound of another device here. It returns once that has
// begun. It goes on after a link was lost, until ctx is done.
func (a *App) playSound(ctx context.Context, from identity.ID) error {
	if a.o.Play == nil {
		return errors.New("this device cannot play sound")
	}
	a.mu.Lock()
	_, loop := a.hearers[from.Onion()]
	a.mu.Unlock()
	if loop {
		return errors.New("it plays the sound of this device already")
	}
	a.stopHeard("") // only one at a time
	ctx, stop := context.WithCancel(ctx)
	h := &heard{from, stop}
	begun := make(chan error, 1)
	a.wg.Go(func() {
		defer stop()
		var lost time.Time
		for {
			err := a.playOnce(ctx, h, func() {
				lost = time.Time{}
				a.mu.Lock()
				if ctx.Err() == nil {
					if old := a.heard; old != nil && old != h { // it began while this one waited for a yes
						old.stop()
					}
					a.heard = h
				}
				a.mu.Unlock()
				a.changed()
				select {
				case begun <- nil:
				default:
				}
			})
			if lost.IsZero() {
				lost = time.Now()
			}
			a.mu.Lock()
			playing := a.heard == h
			a.mu.Unlock()
			var no refused
			if !playing || ctx.Err() != nil || errors.Is(err, sound.ErrEnded) || errors.As(err, &no) || time.Since(lost) > soundWait {
				select {
				case begun <- cmp.Or(err, errAway):
				default:
				}
				a.log.Info("sound has ended", "device", from.Fingerprint(), "err", err)
				break
			}
			if !sleep(ctx, time.Second) {
				break
			}
		}
		a.mu.Lock()
		if a.heard == h {
			a.heard = nil
		}
		a.mu.Unlock()
		a.changed()
	})
	return a.named(from, <-begun)
}

type refused string

func (r refused) Error() string { return string(r) }

func (a *App) playOnce(ctx context.Context, h *heard, begun func()) error {
	delay := torDelay
	for _, l := range append(a.node.Links(), a.node.Friends()...) {
		if l.Peer == h.from && l.Via != "tor" {
			delay = lanDelay
		}
	}
	b, _ := json.Marshal(soundMessage{Do: "listen"})
	ch, err := a.node.Open(h.from, soundService, b)
	if errors.Is(err, link.ErrNotLinked) {
		return errAway
	}
	if err != nil {
		return err
	}
	defer ch.Close()
	defer context.AfterFunc(ctx, func() { ch.Close() })()
	wait := time.AfterFunc(screenAsk+15*time.Second, func() { ch.Close() }) // the user may be asked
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
	begun()
	return sound.Receive(ctx, ch, a.o.Play, delay)
}

func (a *App) receiveSound(l *link.Link, ch link.Channel, extra []byte) {
	var m soundMessage
	if err := json.Unmarshal(extra, &m); err != nil {
		return
	}
	id := l.Peer.Onion()
	u, _, known := a.screenUser(l.Peer)
	if !known {
		return
	}
	if m.Do == "offer" && !u.Friend {
		if err := a.playSound(a.ctx, l.Peer); err != nil {
			fmt.Fprint(ch, clean(err.Error(), 200, false))
			return
		}
		fmt.Fprint(ch, "ok")
		return
	}
	a.mu.Lock()
	_, offered := a.offered[id]
	allowed := !u.Friend && (slices.Contains(a.rules.Sound, id) || offered)
	seen := a.goesOn(id)
	loop := a.heard != nil && a.heard.from == l.Peer
	a.mu.Unlock()
	switch {
	case m.Do != "listen":
		fmt.Fprint(ch, "not understood")
		return
	case a.o.Record == nil:
		fmt.Fprint(ch, "that device cannot give its sound to others")
		return
	case !allowed && !seen && u.Friend:
		fmt.Fprint(ch, "the screen is not shown")
		return
	case !allowed && !seen:
		fmt.Fprint(ch, "it has to be allowed there first, in what it shows about this device")
		return
	case loop:
		fmt.Fprint(ch, "that device plays the sound of this one already")
		return
	}
	ctx, stop := context.WithCancel(a.ctx)
	defer stop()
	in := peek(ch, stop)
	if !allowed && !a.askSound(ctx, l.Peer) {
		fmt.Fprint(ch, "it was not allowed there, or nobody answered")
		return
	}
	h := &hearer{stop, !allowed}
	a.mu.Lock()
	if !allowed && !a.goesOn(id) { // ended meanwhile
		a.mu.Unlock()
		return
	}
	if old := a.hearers[id]; old != nil {
		old.stop()
	}
	a.hearers[id] = h
	silent := a.rules.Quiet && allowed // not for somebody who only watches the screen
	a.mu.Unlock()
	a.changed()
	a.log.Info("gives its sound", "device", l.Peer.Fingerprint())
	if _, err := ch.Write([]byte{0}); err == nil {
		record := a.o.Record
		if silent && a.o.RecordQuiet != nil {
			record = a.o.RecordQuiet
		}
		err = sound.Send(ctx, in, record)
		a.log.Info("sound no longer given", "device", l.Peer.Fingerprint(), "err", err)
	}
	a.mu.Lock()
	if a.hearers[id] == h {
		delete(a.hearers, id)
		select {
		case <-l.Done(): // it may come back
			a.offerLost(id)
		default:
			delete(a.offered, id)
		}
	}
	a.mu.Unlock()
	a.recordOver()
	a.changed()
}

func (a *App) soundDo(r Request) error {
	if r.Action == "quiet" { // from Android, when headphones are unplugged
		a.stopHeard("")
		return nil
	}
	if err := a.trusted(r.ID); err != nil {
		return err
	}
	switch r.Action {
	case "play":
		d, _ := identity.ParseOnion(r.ID)
		return a.playSound(a.ctx, d)
	case "give":
		return a.giveSound(r.ID)
	case "stop":
		x, y := a.stopHeard(r.ID), a.stopHearer(r.ID)
		if !x && !y {
			return errors.New("there is no sound between these devices")
		}
		return nil
	}
	return errors.New("not understood")
}
