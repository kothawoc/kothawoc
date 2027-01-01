package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"

	"personalsync/identity"
	"personalsync/link"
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
	Taken   map[string]string `json:"taken,omitempty"` // address books by the account on the phone they were copied from
	Muted   []string          `json:"muted,omitempty"`
	Allowed []Allowed         `json:"allowed,omitempty"`
	Tunnels []Tunnel          `json:"tunnels,omitempty"`
	// Clipboard has the devices to share it with automatically.
	Clipboard []string `json:"clipboard,omitempty"`
	// NoClip has those for which the user does not want that.
	NoClip []string `json:"noClip,omitempty"`
	// Control has the devices that may use this one's pointer and keyboard.
	Control []string `json:"control,omitempty"`
	// Calls has the devices that may see the calls of this phone, answer them and
	// make some.
	Calls []string `json:"calls,omitempty"`
	// Answers to invitations in the phone's calendar are sent by mail.
	Answers bool `json:"answers,omitempty"`
	// Texts has the devices that may read the text messages on this phone.
	Texts []string `json:"texts,omitempty"`
	// KeepPlaying says not to pause players during the calls of a phone.
	KeepPlaying bool `json:"keepPlaying,omitempty"`
	// Mirror has the devices that may see the notifications of this phone's apps.
	Mirror []string `json:"mirror,omitempty"`
	// Apps has those that had notifications, by their Android names.
	Apps map[string]NotingApp `json:"apps,omitempty"`
	// Media has the devices that may see and control what plays here.
	Media []string `json:"media,omitempty"`
	// Sound has the devices that may play the sound of this one.
	Sound []string `json:"sound,omitempty"`
	// Quiet says to keep this device silent while its sound plays on another one.
	Quiet bool `json:"quiet,omitempty"`
	// Screen has the devices that may see this screen at any time, and ScreenAsk the
	// people who may ask to.
	Screen    []string `json:"screen,omitempty"`
	ScreenAsk []string `json:"screenAsk,omitempty"`
	// Run has the devices that may run the commands.
	Run      []string  `json:"run,omitempty"`
	Commands []Command `json:"commands,omitempty"`
	// Beside tells on which side of this screen that of a device is, so that the
	// pointer can go there.
	Beside map[string]string `json:"beside,omitempty"`
}

// lists has those of devices.
func (r *rules) lists() []*[]string {
	return []*[]string{&r.Muted, &r.Clipboard, &r.NoClip, &r.Control, &r.Calls, &r.Texts, &r.Mirror, &r.Media, &r.Run, &r.Sound, &r.Screen}
}

// listed puts a device on a list, or takes it off.
func listed(l []string, id string, yes bool) []string {
	l = slices.DeleteFunc(l, func(x string) bool { return x == id })
	if yes {
		l = append(l, id)
	}
	return l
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
	var r rules // a copy of all
	b, err := json.Marshal(a.rules)
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	if err != nil {
		return err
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
	old := slices.ContainsFunc(r.Tunnels, func(t Tunnel) bool { return gone(t.Device) }) ||
		slices.ContainsFunc(r.Allowed, func(x Allowed) bool { return slices.ContainsFunc(x.Devices, gone) })
	for _, l := range r.lists() {
		old = old || slices.ContainsFunc(*l, gone)
	}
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
		for _, l := range r.lists() {
			*l = slices.DeleteFunc(*l, gone)
		}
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
	return a.change(func(r *rules) error { r.Muted = listed(r.Muted, id, yes); return nil })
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
	if strings.HasPrefix(target, tunnel.UDP) && !strings.HasPrefix(listen, tunnel.UDP) {
		listen = tunnel.UDP + listen
	} else if strings.HasPrefix(listen, tunnel.UDP) && !strings.HasPrefix(target, tunnel.UDP) {
		target = tunnel.UDP + target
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
	forward, err := listenTunnel(t.Listen)
	if err != nil {
		report(err)
		close(o.done)
		return err
	}
	a.wg.Go(func() {
		defer close(o.done)
		if err := forward(ctx, a.node, peer, t.Target, report); err != nil {
			report(err)
		}
	})
	return nil
}

type forwarder func(context.Context, *link.Node, identity.ID, string, func(error)) error

// listenTunnel only accepts programs on this device.
func listenTunnel(addr string) (forwarder, error) {
	if at, ok := strings.CutPrefix(addr, tunnel.UDP); ok {
		u, err := net.ResolveUDPAddr("udp", at)
		if err != nil {
			return nil, err
		}
		if !u.IP.IsLoopback() {
			return nil, fmt.Errorf("%s can be reached by other devices, use 127.0.0.1", at)
		}
		c, err := net.ListenUDP("udp", u)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, n *link.Node, peer identity.ID, target string, report func(error)) error {
			return tunnel.ForwardUDP(ctx, c, n, peer, target, report)
		}, nil
	}
	ln, err := listenLocal(addr)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, n *link.Node, peer identity.ID, target string, report func(error)) error {
		return tunnel.Forward(ctx, ln, n, peer, target, report)
	}, nil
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
