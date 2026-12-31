package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"personalsync/identity"
	"personalsync/tunnel"
)

// rulesFile is not synced: a device must not be able to give itself access to
// another one.
const rulesFile = "rules.json"

// all stands for every trusted device, now and later.
const all = "all"

// rules is what this device lets others do, and its own tunnels. Devices are
// onion addresses.
type rules struct {
	Muted   []string  `json:"muted,omitempty"`
	Allowed []Allowed `json:"allowed,omitempty"`
	Tunnels []Tunnel  `json:"tunnels,omitempty"`
	// Clipboard has the devices to share it with.
	Clipboard []string `json:"clipboard,omitempty"`
	// Control has the devices that may use this one's pointer and keyboard.
	Control []string `json:"control,omitempty"`
	// Calls has the devices that may see the calls of this phone, answer them and
	// make some.
	Calls []string `json:"calls,omitempty"`
	// Mirror has the devices that may see the notifications of this phone's apps.
	Mirror []string `json:"mirror,omitempty"`
	// Media has the devices that may see and control what plays here.
	Media []string `json:"media,omitempty"`
	// Beside tells on which side of this screen that of a device is, so that the
	// pointer can go there.
	Beside map[string]string `json:"beside,omitempty"`
}

// Allowed is an address that other devices may reach through this one.
type Allowed struct {
	Target  string   `json:"target"`
	Devices []string `json:"devices"` // or "all"
}

// Tunnel makes Target, as seen from another device, available on this one.
type Tunnel struct {
	Listen  string `json:"listen"`
	Device  string `json:"device"`
	Target  string `json:"target"`
	Problem string `json:"problem,omitempty"` // not saved
}

type openTunnel struct {
	stop    context.CancelFunc
	done    chan struct{}
	problem string
}

// change saves the rules after f changed a copy of them.
func (a *App) change(f func(*rules) error) error {
	a.mu.Lock()
	defer a.changed()
	defer a.mu.Unlock()
	r := rules{Muted: slices.Clone(a.rules.Muted), Tunnels: slices.Clone(a.rules.Tunnels), Clipboard: slices.Clone(a.rules.Clipboard), Control: slices.Clone(a.rules.Control), Beside: maps.Clone(a.rules.Beside), Calls: slices.Clone(a.rules.Calls), Mirror: slices.Clone(a.rules.Mirror), Media: slices.Clone(a.rules.Media)}
	for _, x := range a.rules.Allowed {
		r.Allowed = append(r.Allowed, Allowed{x.Target, slices.Clone(x.Devices)})
	}
	if err := f(&r); err != nil {
		return err
	}
	if err := a.Profile.Save(rulesFile, r); err != nil {
		return err
	}
	a.rules = r
	return nil
}

// trusted checks the address of a device that a rule is for.
func (a *App) trusted(id string) error {
	d, err := identity.ParseOnion(id)
	if err != nil {
		return err
	}
	if !a.Profile.Trusted(d) {
		return errors.New("not one of your devices")
	}
	return nil
}

// forgetRemoved drops the rules for devices that are no longer trusted, so that
// they do not count again if one is ever paired again.
func (a *App) forgetRemoved() {
	gone := func(id string) bool { return id != all && a.trusted(id) != nil }
	a.mu.Lock()
	r := a.rules
	old := slices.ContainsFunc(r.Muted, gone) || slices.ContainsFunc(r.Clipboard, gone) || slices.ContainsFunc(r.Control, gone) || slices.ContainsFunc(r.Calls, gone) || slices.ContainsFunc(r.Mirror, gone) || slices.ContainsFunc(r.Media, gone) || slices.ContainsFunc(r.Tunnels, func(t Tunnel) bool { return gone(t.Device) }) ||
		slices.ContainsFunc(r.Allowed, func(x Allowed) bool { return slices.ContainsFunc(x.Devices, gone) })
	for id := range r.Beside {
		old = old || gone(id)
	}
	a.mu.Unlock()
	if !old {
		return
	}
	var closed []string
	err := a.change(func(r *rules) error {
		closed = nil
		r.Muted = slices.DeleteFunc(r.Muted, gone)
		r.Clipboard = slices.DeleteFunc(r.Clipboard, gone)
		r.Control = slices.DeleteFunc(r.Control, gone)
		r.Calls = slices.DeleteFunc(r.Calls, gone)
		r.Mirror = slices.DeleteFunc(r.Mirror, gone)
		r.Media = slices.DeleteFunc(r.Media, gone)
		maps.DeleteFunc(r.Beside, func(id, _ string) bool { return gone(id) })
		for i := range r.Allowed {
			r.Allowed[i].Devices = slices.DeleteFunc(r.Allowed[i].Devices, gone)
		}
		r.Allowed = slices.DeleteFunc(r.Allowed, func(x Allowed) bool { return len(x.Devices) == 0 })
		r.Tunnels = slices.DeleteFunc(r.Tunnels, func(t Tunnel) bool {
			if gone(t.Device) {
				closed = append(closed, t.Listen)
				return true
			}
			return false
		})
		return nil
	})
	if err != nil {
		a.log.Error("cannot save the rules", "err", err)
		return
	}
	for _, l := range closed {
		a.closeTunnel(l)
	}
}

func (a *App) mute(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	return a.change(func(r *rules) error {
		r.Muted = slices.DeleteFunc(r.Muted, func(x string) bool { return x == id })
		if yes {
			r.Muted = append(r.Muted, id)
		}
		return nil
	})
}

func (a *App) muted(id identity.ID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.rules.Muted, id.Onion())
}

// mayReach is asked for each connection that another device wants.
func (a *App) mayReach(peer identity.ID, target string) bool {
	if !a.Profile.Trusted(peer) {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(a.rules.Allowed, func(x Allowed) bool {
		return x.Target == target && (slices.Contains(x.Devices, all) || slices.Contains(x.Devices, peer.Onion()))
	})
}

func (a *App) allow(target, id string) error {
	target, err := tunnel.Target(target)
	if err != nil {
		return err
	}
	if id != all {
		if err := a.trusted(id); err != nil {
			return err
		}
	}
	return a.change(func(r *rules) error {
		i := slices.IndexFunc(r.Allowed, func(x Allowed) bool { return x.Target == target })
		if i < 0 {
			i = len(r.Allowed)
			r.Allowed = append(r.Allowed, Allowed{Target: target})
		}
		if x := &r.Allowed[i]; !slices.Contains(x.Devices, id) {
			x.Devices = append(x.Devices, id)
		}
		return nil
	})
}

// deny takes back allow, for everyone if id is empty.
func (a *App) deny(target, id string) error {
	target, err := tunnel.Target(target)
	if err != nil {
		return err
	}
	return a.change(func(r *rules) error {
		i := slices.IndexFunc(r.Allowed, func(x Allowed) bool { return x.Target == target })
		if i < 0 {
			return fmt.Errorf("%s was not allowed", target)
		}
		x := &r.Allowed[i]
		if id != "" && id != all && slices.Contains(x.Devices, all) {
			return fmt.Errorf("%s is allowed for all devices; take that back first", target)
		}
		n := len(x.Devices)
		x.Devices = slices.DeleteFunc(x.Devices, func(d string) bool { return id == "" || d == id })
		if len(x.Devices) == n {
			return fmt.Errorf("%s was not allowed for that device", target)
		}
		if len(x.Devices) == 0 {
			r.Allowed = slices.Delete(r.Allowed, i, i+1)
		}
		return nil
	})
}

// tunnels is for State. a.mu is held.
func (a *App) tunnels() ([]Tunnel, []Allowed) {
	t, w := append([]Tunnel{}, a.rules.Tunnels...), append([]Allowed{}, a.rules.Allowed...)
	for i := range t {
		if o := a.open[t[i].Listen]; o != nil {
			t[i].Problem = o.problem
		}
	}
	return t, w
}

func (a *App) startTunnels() {
	for _, t := range slices.Clone(a.rules.Tunnels) {
		if err := a.openTunnel(t); err != nil {
			a.log.Warn("tunnel", "listen", t.Listen, "err", err)
		}
	}
}

func (a *App) addTunnel(listen, device, target string) error {
	listen, err := tunnel.Target(listen)
	if err != nil {
		return err
	}
	if target, err = tunnel.Target(target); err != nil {
		return err
	}
	if err := a.trusted(device); err != nil {
		return err
	}
	t := Tunnel{Listen: listen, Device: device, Target: target}
	a.mu.Lock()
	used := a.open[listen] != nil
	a.mu.Unlock()
	if used {
		return fmt.Errorf("there already is a tunnel at %s", listen)
	}
	if err := a.openTunnel(t); err != nil {
		a.closeTunnel(listen)
		return err
	}
	if err := a.change(func(r *rules) error { r.Tunnels = append(r.Tunnels, t); return nil }); err != nil {
		a.closeTunnel(listen)
		return err
	}
	return nil
}

func (a *App) removeTunnel(listen string) error {
	listen, err := tunnel.Target(listen)
	if err != nil {
		return err
	}
	err = a.change(func(r *rules) error {
		n := len(r.Tunnels)
		r.Tunnels = slices.DeleteFunc(r.Tunnels, func(t Tunnel) bool { return t.Listen == listen })
		if len(r.Tunnels) == n {
			return fmt.Errorf("there is no tunnel at %s", listen)
		}
		return nil
	})
	if err != nil {
		return err
	}
	a.closeTunnel(listen)
	return nil
}

// openTunnel starts one. If that fails, the reason is also in State.
func (a *App) openTunnel(t Tunnel) error {
	peer, err := identity.ParseOnion(t.Device)
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancel(a.ctx)
	o := &openTunnel{stop: stop, done: make(chan struct{})}
	a.mu.Lock()
	if a.open[t.Listen] != nil {
		a.mu.Unlock()
		stop()
		return fmt.Errorf("there already is a tunnel at %s", t.Listen)
	}
	a.open[t.Listen] = o
	a.mu.Unlock()
	report := func(err error) {
		s := ""
		if err != nil {
			s = err.Error()
		}
		a.mu.Lock()
		same := o.problem == s
		o.problem = s
		a.mu.Unlock()
		if !same {
			a.log.Info("tunnel", "listen", t.Listen, "to", t.Target, "problem", s)
			a.changed()
		}
	}
	ln, err := listenLocal(t.Listen) // only for programs on this device
	if err != nil {
		report(err)
		close(o.done)
		return err
	}
	a.wg.Go(func() {
		defer close(o.done)
		if err := tunnel.Forward(ctx, ln, a.node, peer, t.Target, report); err != nil {
			report(err)
		}
	})
	return nil
}

func (a *App) closeTunnel(listen string) {
	a.mu.Lock()
	o := a.open[listen]
	delete(a.open, listen)
	a.mu.Unlock()
	if o != nil {
		o.stop()
		<-o.done
	}
}
