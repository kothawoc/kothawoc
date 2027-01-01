package app

import (
	"errors"
	"fmt"
	"time"

	"personalsync/battery"
	"personalsync/identity"
)

const (
	// statusService tells a device how this one is.
	statusService = "status@personalsync.v1"
	// findService makes a device ring, so that it can be found. All devices of the
	// user may do so: it is too late to allow it once one is lost.
	findService = "find@personalsync.v1"
)

const (
	lowBattery = 15 // percent
	batteryAge = time.Minute
)

// Battery is that of a device.
type Battery struct {
	Percent  int  `json:"percent"`
	Charging bool `json:"charging"`
}

type status struct {
	Battery *Battery `json:"battery"` // nil if it has none
	Ring    bool     `json:"ring"`    // whether it can, to be found
	Sound   bool     `json:"sound"`   // whether it can give its own
	Speaker bool     `json:"speaker"` // or play that of others
	Screen  bool     `json:"screen"`  // it can show its screen
	Hands   bool     `json:"hands"`   // it can be controlled with a mouse and keyboard
	Touch   bool     `json:"touch"`   // and is made for fingers
	Camera  bool     `json:"camera"`  // it can make a camera of what another one films
	Texts   bool     `json:"texts"`   // the receiver may read the text messages on it
}

type findMessage struct {
	Stop bool `json:"stop,omitempty"`
}

// watchBattery tells the other devices about the battery of this one.
func (a *App) watchBattery() {
	for {
		if b := a.o.Battery(); b != nil {
			a.mu.Lock()
			changed := a.battery == nil || *a.battery != *b
			a.battery = b
			a.mu.Unlock()
			if changed {
				a.changed()
				for id := range a.linkedNow() {
					a.wg.Go(func() { a.tellStatus(id) })
				}
			}
		}
		if !sleep(a.ctx, batteryAge) {
			return
		}
	}
}

// linkedNow has the devices with a link.
func (a *App) linkedNow() map[identity.ID]bool {
	m := map[identity.ID]bool{}
	for _, l := range a.node.Links() {
		m[l.Peer] = true
	}
	return m
}

func (a *App) tellStatus(to identity.ID) {
	a.mu.Lock()
	b := a.battery
	a.mu.Unlock()
	s := status{Battery: b, Ring: a.o.Ring != nil, Sound: a.o.Record != nil && !a.o.RecordAsks, Speaker: a.o.Play != nil, Screen: a.o.Screen != nil, Hands: a.o.Remote != nil, Touch: a.o.Touch, Camera: a.o.ShowCamera != nil, Texts: a.o.Texts != nil && a.allowsTexts(to.Onion())}
	if s == (status{}) && a.o.Texts == nil { // it may have to tell that this is over
		return
	}
	if err := a.tell(to, statusService, s); err != nil && !errors.Is(err, errAway) {
		a.log.Info("status not sent", "device", to.Fingerprint(), "err", err)
	}
}

func (a *App) receiveStatus(from identity.ID, s status) error {
	if s.Battery != nil && (s.Battery.Percent < 0 || s.Battery.Percent > 100) {
		return errors.New("not understood")
	}
	id := from.Onion()
	a.mu.Lock()
	a.statuses[id] = s
	// It may not know yet, such as after it was started.
	low := s.Battery != nil && s.Battery.Percent <= lowBattery && !s.Battery.Charging
	same := s.Battery == nil || a.lowTold[id] == low
	if !same {
		a.lowTold[id] = low
	}
	a.mu.Unlock()
	a.changed()
	if same || a.o.Notify == nil || a.muted(from) {
		return nil
	}
	n := Note{ID: "battery " + id, From: DeviceName(a.Profile, from), Title: "Battery is low", Text: fmt.Sprintf("%d %% left.", s.Battery.Percent)}
	if !low {
		n = Note{ID: n.ID, Gone: true}
	}
	a.o.Notify(n)
	return nil
}

// Find makes a device ring until its user stops it, or this one does.
func (a *App) Find(id string, stop bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	d, _ := identity.ParseOnion(id)
	return a.named(d, a.tell(d, findService, findMessage{Stop: stop}))
}

func (a *App) receiveFind(from identity.ID, m findMessage) error {
	if a.o.Ring == nil {
		return errors.New("that device cannot ring")
	}
	a.log.Info("asked to ring", "device", from.Fingerprint(), "stop", m.Stop)
	return a.o.Ring(!m.Stop, DeviceName(a.Profile, from))
}

// LinuxBattery is for Options.Battery.
func LinuxBattery() *Battery {
	p, c, ok := battery.Read()
	if !ok {
		return nil
	}
	return &Battery{Percent: p, Charging: c}
}
