package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"sync"

	"personalsync/dav"
	"personalsync/identity"
	"personalsync/lan"
	"personalsync/ldap"
	"personalsync/link"
	"personalsync/localtls"
	"personalsync/mail/account"
	"personalsync/mail/fetch"
	"personalsync/mail/moxserver"
	"personalsync/mail/send"
	"personalsync/mount"
	"personalsync/profile"
	"personalsync/transport/tor"
)

// featuresFile has what the user switched on or off on this device. It is not
// synced, as a phone and a server at home need different things.
const featuresFile = "features.json"

// Features can be switched on and off while the program runs. "phone" is only
// for Android, and off until the user wants it. So is "folder", which shows
// encrypted files to all programs.
var Features = []string{"imap", "smtp", "dav", "ldap", "nntp", "tls", "fetch", "lan", "tor", "phone", "folder"}

// forPrograms are the ones that programs on this device connect to.
var forPrograms = []string{"smtp", "dav", "ldap", "nntp", "imap"}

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
	case "phone", "folder":
		return false
	}
	return *a.addr(name) != ""
}

func (a *App) addr(name string) *string {
	return map[string]*string{"imap": &a.o.IMAP, "smtp": &a.o.SMTP, "dav": &a.o.DAV, "ldap": &a.o.LDAP, "nntp": &a.o.NNTP}[name]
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
	for _, name := range []string{"tls", "smtp", "dav", "ldap", "nntp", "imap", "fetch", "lan", "tor", "phone", "folder"} {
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
	case "folder":
		a.showFolder(p)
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

// showFolder lets programs use the files as if they were not encrypted. That it
// does not work is no reason to stop.
func (a *App) showFolder(p *part) {
	if !a.Profile.Storage().Encrypted {
		return // it is an ordinary folder already
	}
	s := Service{Name: "folder", Addr: filepath.Join(a.Profile.Runtime, "files")}
	show := a.o.Mount
	if show == nil {
		show = mount.Open
	}
	f, err := show(a.folder, s.Addr, a.log)
	if err != nil {
		a.log.Warn("the folder cannot be shown to programs", "err", err)
		s.Problem = err.Error()
		a.addService(s)
		return
	}
	a.addService(s)
	p.wg.Go(func() {
		<-p.ctx.Done()
		if err := f.Close(); err != nil {
			a.log.Warn("the folder is still shown", "err", err)
		}
	})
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
	addr := *a.addr(name)
	if addr == "" {
		d := Defaults()
		addr = *(&App{o: d}).addr(name)
	}
	ln, err := listenLocal(addr)
	if err != nil {
		if a.o.Must[name] {
			return fmt.Errorf("-%s: %w", name, err)
		}
		// Such as another profile running.
		a.log.Warn("not available to programs, choose another address with -"+name, "err", err)
		a.addService(Service{Name: name, Addr: addr, Problem: err.Error()})
		return nil
	}
	a.log.Info("ready for programs", "service", name, "addr", ln.Addr())
	s := Service{Name: name, Addr: ln.Addr().String()}
	if a.on("tls") {
		var cert tls.Certificate
		if cert, err = localtls.Load(a.Profile.Dir, a.Profile); err != nil {
			ln.Close()
			return err
		}
		to := *ln.Addr().(*net.TCPAddr)
		to.Port += TLSOffset
		sec, err := listenLocal(to.String())
		if err != nil {
			ln.Close()
			return fmt.Errorf("-tls: %w", err)
		}
		a.log.Info("ready for programs", "service", name+" with TLS", "addr", sec.Addr())
		s.TLS = sec.Addr().String()
		p.wg.Go(func() {
			if err := localtls.Forward(p.ctx, sec, cert, s.Addr); err != nil {
				a.log.Error("TLS stopped", "service", name, "err", err)
			}
		})
	}
	a.addService(s)
	p.wg.Go(func() { serve(ln) })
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
