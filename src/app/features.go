package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"sync"

	"kothawoc/dav"
	"kothawoc/identity"
	"kothawoc/lan"
	"kothawoc/ldap"
	"kothawoc/link"
	"kothawoc/localtls"
	"kothawoc/mail/account"
	"kothawoc/mail/fetch"
	"kothawoc/mail/moxserver"
	"kothawoc/mail/send"
	"kothawoc/profile"
	"kothawoc/transport/tor"
)

// featuresFile has what the user switched on or off on this device. It is not
// synced, as a phone and a server at home need different things.
const featuresFile = "features.json"

// Features can be switched on and off while the program runs. "phone" is only
// for Android, and off until the user wants it.
var Features = []string{"imap", "smtp", "dav", "ldap", "nntp", "matrix", "xmpp", "syncthing", "tls", "fetch", "lan", "tor", "phone"}

// forPrograms are the ones that programs on this device connect to.
var forPrograms = []string{"smtp", "dav", "ldap", "nntp", "matrix", "xmpp", "imap", "syncthing"}

// hasTLS says whether a service has a second port for encrypted connections.
// Syncthing encrypts by itself, at the usual one.
func hasTLS(name string) bool { return name != "syncthing" }

// part is a feature that is on.
type part struct {
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup
}

func (a *App) on(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.parts[name] != nil
}

// wanted says whether a feature should be on.
func (a *App) wanted(name string) bool {
	if on, ok := a.chosen[name]; ok && !a.o.Must[name] {
		return on
	}
	switch name {
	case "tls":
		return a.o.TLS
	case "fetch":
		return a.o.Fetch
	case "lan":
		return a.o.LAN
	case "tor":
		return a.o.Tor
	case "phone":
		return false
	}
	return *a.addr(name) != ""
}

func (a *App) addr(name string) *string {
	return map[string]*string{"imap": &a.o.IMAP, "smtp": &a.o.SMTP, "dav": &a.o.DAV, "ldap": &a.o.LDAP, "nntp": &a.o.NNTP, "matrix": &a.o.Matrix, "xmpp": &a.o.XMPP, "syncthing": &a.o.Syncthing}[name]
}

func (a *App) startFeatures() (err error) {
	if a.pass, err = a.Profile.AppPassword(); err != nil {
		return err
	}
	a.sender = &send.Sender{
		Files: a.files, Self: a.Profile.ID, Log: a.log,
		Sign: a.signMail, Friend: a.mailFriend, Rule: a.mailRule,
		Name: func(id identity.ID) string { return DeviceName(a.Profile, id) },
		Gone: a.group.Gone, Devices: a.devices, Tor: a.dialTor, Password: a.Profile.MailPassword,
	}
	a.forgetPasswords()
	a.wg.Go(func() { a.sender.Run(a.ctx) })
	a.switching.Lock()
	defer a.switching.Unlock()
	if a.o.Phone != nil && !a.wanted("phone") {
		// In case it was stopped before this was done.
		if err := a.o.Phone.Close(); err != nil {
			a.log.Warn("calendar and contacts of the phone", "err", err)
		}
	}
	// Encryption first, as the others look whether it is on.
	for _, name := range []string{"tls", "smtp", "dav", "ldap", "nntp", "matrix", "xmpp", "imap", "syncthing", "fetch", "lan", "tor", "phone"} {
		if a.wanted(name) {
			if err := a.startPart(name); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetFeature switches a feature on or off, now and for later starts.
func (a *App) SetFeature(name string, on bool) error {
	if !slices.Contains(Features, name) {
		return fmt.Errorf("unknown feature %q", name)
	}
	a.switching.Lock()
	defer a.switching.Unlock()
	if a.ctx.Err() != nil {
		return a.ctx.Err()
	}
	if name == "phone" && on && a.o.Phone == nil {
		return errNoPhone
	}
	if err := SaveFeature(a.Profile, name, on); err != nil {
		return err
	}
	defer a.changed()
	if a.on(name) == on {
		return nil
	}
	a.log.Info("feature switched", "name", name, "on", on)
	if name != "tls" {
		if on {
			return a.startPart(name)
		}
		if name == "phone" {
			return a.leavePhone()
		}
		a.stopPart(name)
		return nil
	}
	// The others have to start again.
	var again []string
	for _, n := range forPrograms {
		if a.on(n) {
			a.stopPart(n)
			again = append(again, n)
		}
	}
	var errs []error
	if on {
		errs = append(errs, a.startPart(name))
	} else {
		a.stopPart(name)
	}
	for _, n := range again {
		errs = append(errs, a.startPart(n))
	}
	return errors.Join(errs...)
}

// SaveFeature sets it for the next start, when the program is not running.
func SaveFeature(p *profile.Profile, name string, on bool) error {
	if !slices.Contains(Features, name) {
		return fmt.Errorf("unknown feature %q", name)
	}
	l := map[string]bool{}
	if err := p.Load(featuresFile, &l); err != nil {
		return err
	}
	l[name] = on
	return p.Save(featuresFile, l)
}

// SavedFeatures returns which are on at the next start, if the program is not
// told otherwise.
func SavedFeatures(p *profile.Profile) (map[string]bool, error) {
	a := App{o: Defaults(), chosen: map[string]bool{}}
	err := p.Load(featuresFile, &a.chosen)
	out := map[string]bool{}
	for _, name := range Features {
		out[name] = a.wanted(name)
	}
	return out, err
}

func (a *App) startPart(name string) error {
	p := &part{}
	p.ctx, p.stop = context.WithCancel(a.ctx)
	a.mu.Lock()
	a.parts[name] = p
	a.mu.Unlock()
	err := a.runPart(name, p)
	if err != nil {
		a.stopPart(name)
	}
	return err
}

func (a *App) stopPart(name string) {
	a.mu.Lock()
	p := a.parts[name]
	delete(a.parts, name)
	a.services = slices.DeleteFunc(a.services, func(s Service) bool { return s.Name == name })
	if name == "tor" {
		a.torReady = nil
	}
	a.mu.Unlock()
	if p == nil {
		return
	}
	p.stop()
	if via := map[string]string{"lan": lan.Via, "tor": "tor"}[name]; via != "" {
		for _, l := range append(a.node.Links(), a.node.Friends()...) {
			if l.Via == via {
				l.Close()
			}
		}
	}
	p.wg.Wait()
	if name == "tor" {
		a.setTor(TorState{})
	}
}

func (a *App) runPart(name string, p *part) error {
	switch name {
	case "smtp":
		return a.serve(p, name, func(ln net.Listener) {
			defer context.AfterFunc(p.ctx, func() { ln.Close() })()
			if err := a.sender.Serve(ln, moxserver.User, a.pass); err != nil && p.ctx.Err() == nil {
				a.log.Error("accepting mail stopped", "err", err)
			}
		})
	case "dav":
		return a.serve(p, name, func(ln net.Listener) {
			serveDAV(p.ctx, ln, (&dav.Server{Store: a.files, Folder: a.folder, Log: a.log}).Handler(a.pass), a.log)
		})
	case "ldap":
		return a.serve(p, name, func(ln net.Listener) {
			if err := (&ldap.Server{Store: a.files}).Serve(ln, a.pass, p.ctx.Done()); err != nil {
				a.log.Error("ldap stopped", "err", err)
			}
		})
	case "nntp":
		return a.serve(p, name, func(ln net.Listener) {
			if err := a.serveNews(p, ln); err != nil {
				a.log.Error("newsreaders cannot connect any more", "err", err)
			}
		})
	case "matrix":
		return a.serve(p, name, func(ln net.Listener) {
			if err := a.serveMatrix(p, ln); err != nil {
				a.log.Error("Matrix programs cannot connect any more", "err", err)
			}
		})
	case "xmpp":
		return a.serve(p, name, func(ln net.Listener) {
			if err := a.serveXMPP(p, ln); err != nil {
				a.log.Error("XMPP programs cannot connect any more", "err", err)
			}
		})
	case "syncthing":
		return a.serve(p, name, func(ln net.Listener) {
			if err := a.relay.Serve(p.ctx, ln); err != nil {
				a.log.Error("Syncthing cannot connect any more", "err", err)
			}
		})
	case "imap":
		return a.serve(p, name, func(ln net.Listener) {
			if err := serveMail(p.ctx, ln, a.Profile, a.files, a.pass, a.log); err != nil {
				a.log.Error("mail stopped", "err", err)
			}
		})
	case "fetch":
		st := a.Profile.Storage()
		progress, err := st.IndexDisk(filepath.Join(a.Profile.Dir, st.Index))
		if err != nil {
			return err
		}
		p.wg.Go(func() {
			defer progress.Close()
			(&fetch.Fetcher{Self: a.Profile.ID, Password: a.Profile.MailPassword, Files: a.files, Progress: progress, Log: a.log, Tor: a.dialTor, Look: a.lookAtMail, Wakes: a.wakes}).Run(p.ctx)
		})
	case "phone":
		return a.startPhone(p)
	case "lan":
		for _, l := range append(a.node.Links(), a.node.Friends()...) {
			a.wg.Go(func() { a.keepLAN(l) })
		}
	case "tor":
		// Tor is slow to start, so nothing else waits for it.
		a.setTor(TorState{Text: "Starting"})
		tr, err := tor.Open(filepath.Join(a.Profile.State, "tor"), a.Profile.Key)
		if err != nil {
			return err
		}
		p.wg.Go(func() {
			defer tr.Close()
			if err := a.runTor(p.ctx, tr); err != nil && p.ctx.Err() == nil {
				a.log.Error("tor stopped", "err", err)
				a.setTor(TorState{Problem: err.Error()})
			}
		})
	}
	return nil
}

// dialTor connects to a mail server.
func (a *App) dialTor(ctx context.Context, addr string) (net.Conn, error) {
	a.mu.Lock()
	t, ok := a.torReady.(*tor.Transport)
	a.mu.Unlock()
	if !ok {
		return nil, account.ErrNoTor
	}
	return t.DialHost(ctx, addr)
}

// devices are those in the group, with this one.
func (a *App) devices() []identity.ID {
	out := []identity.ID{a.Profile.ID}
	peers, _ := a.Profile.Peers()
	for _, p := range peers {
		out = append(out, p.ID)
	}
	return out
}

// serve starts a service for programs on this device.
func (a *App) serve(p *part, name string, serve func(net.Listener)) error {
	addr := a.wantedAddr(name)
	ln, err := listenLocal(addr)
	if err != nil {
		if a.o.Must[name] {
			return fmt.Errorf("-%s: %w", name, err)
		}
		// Such as another profile running.
		a.log.Warn("not available to programs, choose another port in the settings or with \"kothawoc port\"", "service", name, "err", err)
		a.addService(Service{Name: name, Addr: addr, Problem: err.Error()})
		return nil
	}
	a.log.Info("ready for programs", "service", name, "addr", ln.Addr())
	s := Service{Name: name, Addr: ln.Addr().String()}
	if a.on("tls") && hasTLS(name) {
		// The rest works without it, so this is no reason to stop.
		if err := a.serveTLS(p, &s, *ln.Addr().(*net.TCPAddr)); err != nil {
			if a.o.Must["tls"] {
				ln.Close()
				return fmt.Errorf("-tls: %w", err)
			}
			a.log.Warn("no encrypted connections for programs", "service", name, "err", err)
			s.TLSProblem = err.Error()
		}
	}
	a.addService(s)
	p.wg.Go(func() { serve(ln) })
	return nil
}

// serveTLS accepts encrypted connections too, for the service at an address.
func (a *App) serveTLS(p *part, s *Service, to net.TCPAddr) error {
	cert, err := localtls.Load(a.Profile.Dir, a.Profile)
	if err != nil {
		return err
	}
	to.Port = Port{Port: to.Port, TLS: a.ports[s.Name].TLS}.secure()
	sec, err := listenLocal(to.String())
	if err != nil {
		return err
	}
	name, plain := s.Name, s.Addr
	a.log.Info("ready for programs", "service", name+" with TLS", "addr", sec.Addr())
	s.TLS = sec.Addr().String()
	p.wg.Go(func() {
		if err := localtls.Forward(p.ctx, sec, cert, plain); err != nil {
			a.log.Error("TLS stopped", "service", name, "err", err)
		}
	})
	return nil
}

func (a *App) addService(s Service) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.services = append(a.services, s)
}

// keepLAN moves a link that goes through Tor to the local network, as long as
// that is wanted.
func (a *App) keepLAN(l *link.Link) {
	a.mu.Lock()
	p := a.parts["lan"]
	a.mu.Unlock()
	if p != nil && l.Via == "tor" {
		a.lan.Keep(p.ctx, l)
	}
}
