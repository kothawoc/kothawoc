package app

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"

	"kothawoc/profile"
)

// portsFile has the ports that the user chose for programs on this device. Like
// featuresFile, it is not synced.
const portsFile = "ports.json"

// Port says where programs find a service. TLS is for encrypted connections.
type Port struct {
	Port int `json:"port,omitempty"` // 0 is the usual one
	TLS  int `json:"tls,omitempty"`  // 0 is Port and TLSOffset
}

func (p Port) secure() int {
	if p.TLS != 0 {
		return p.TLS
	}
	if p.Port+TLSOffset > 65535 {
		return p.Port - TLSOffset
	}
	return p.Port + TLSOffset
}

// wantedAddr is where a service should be. a.switching or a.mu is held.
func (a *App) wantedAddr(name string) string {
	addr := *a.addr(name)
	if addr == "" {
		addr = *(&App{o: Defaults()}).addr(name)
	}
	if addr == "" {
		addr = DefaultSyncthing // the only one that is not on by itself
	}
	if p := a.ports[name].Port; p != 0 && !a.o.Must[name] {
		if host, _, err := net.SplitHostPort(addr); err == nil {
			addr = net.JoinHostPort(host, strconv.Itoa(p))
		}
	}
	return addr
}

// allPorts returns the ports of all services, also of those that are off.
func (a *App) allPorts() map[string]Port {
	out := map[string]Port{}
	for _, name := range forPrograms {
		_, s, _ := net.SplitHostPort(a.wantedAddr(name))
		n, _ := strconv.Atoi(s)
		p := Port{Port: n, TLS: a.ports[name].TLS}
		if p.TLS = p.secure(); !hasTLS(name) {
			p.TLS = 0
		}
		out[name] = p
	}
	return out
}

func checkPort(name string, p Port) error {
	if !slices.Contains(forPrograms, name) {
		return fmt.Errorf("%q has no port", name)
	}
	if p.Port < 0 || p.Port > 65535 || p.TLS < 0 || p.TLS > 65535 {
		return errors.New("a port is a number from 1 to 65535")
	}
	if p.Port != 0 && p.Port == p.TLS {
		return errors.New("the two ports have to be different")
	}
	return nil
}

// SetPort moves a service for programs to other ports, now and for later starts.
// If something else uses one, nothing changes.
func (a *App) SetPort(name string, p Port) error {
	if err := checkPort(name, p); err != nil {
		return err
	}
	a.switching.Lock()
	defer a.switching.Unlock()
	if a.ctx.Err() != nil {
		return a.ctx.Err()
	}
	if a.o.Must[name] {
		return fmt.Errorf("it was started with -%s, which goes before this", name)
	}
	old, on := a.ports[name], a.on(name)
	set := func(p Port) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.ports[name] = p; p == (Port{}) {
			delete(a.ports, name)
		}
	}
	// Its own ports are free only once it has stopped.
	if on {
		a.stopPart(name)
	}
	set(p)
	err := a.tryPorts(name)
	if err == nil {
		err = a.Profile.Save(portsFile, a.ports)
	}
	if err != nil {
		set(old)
	}
	if on {
		err = errors.Join(err, a.startPart(name))
	}
	a.changed()
	return err
}

// tryPorts says whether a service could be at the ports it should have.
func (a *App) tryPorts(name string) error {
	addr := a.wantedAddr(name)
	try := func(addr string) error {
		ln, err := listenLocal(addr)
		if err != nil {
			return err
		}
		return ln.Close()
	}
	if err := try(addr); err != nil {
		return err
	}
	if !a.on("tls") || !hasTLS(name) {
		return nil
	}
	host, _, _ := net.SplitHostPort(addr)
	return try(net.JoinHostPort(host, strconv.Itoa(a.allPorts()[name].TLS)))
}

// SavePort sets it for the next start, when the program is not running.
func SavePort(p *profile.Profile, name string, port Port) error {
	if err := checkPort(name, port); err != nil {
		return err
	}
	l := map[string]Port{}
	if err := p.Load(portsFile, &l); err != nil {
		return err
	}
	if l[name] = port; port == (Port{}) {
		delete(l, name)
	}
	return p.Save(portsFile, l)
}

// SavedPorts returns those of the next start, if the program is not told otherwise.
func SavedPorts(p *profile.Profile) (map[string]Port, error) {
	a := App{o: Defaults(), ports: map[string]Port{}}
	err := p.Load(portsFile, &a.ports)
	return a.allPorts(), err
}
