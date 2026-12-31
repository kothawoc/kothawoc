// Package app is the whole program without a user interface. The graphical
// application, on Linux and Android, and the command line program both run it.
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"path/filepath"
	"sync"
	"time"

	"personalsync/dav"
	"personalsync/disk"
	"personalsync/filesync"
	"personalsync/group"
	"personalsync/identity"
	"personalsync/lan"
	"personalsync/ldap"
	"personalsync/link"
	"personalsync/localtls"
	"personalsync/mail"
	"personalsync/mail/account"
	"personalsync/mail/fetch"
	"personalsync/mail/moxserver"
	"personalsync/mail/send"
	"personalsync/mail/sign"
	"personalsync/pim"
	"personalsync/profile"
	"personalsync/store"
	"personalsync/transport/tcp"
	"personalsync/transport/tor"
	"personalsync/tunnel"
)

// Where programs on this device connect, unless told otherwise.
const (
	DefaultDAV  = "127.0.0.1:5233"
	DefaultLDAP = "127.0.0.1:5389"
	DefaultIMAP = "127.0.0.1:5143"
	DefaultSMTP = "127.0.0.1:5587"
	TLSOffset   = 10000 // from the port without encryption
)

// Options say what to run.
type Options struct {
	Tor, LAN, TLS, Fetch bool
	// Addresses for programs on this device. Empty means none.
	DAV, LDAP, IMAP, SMTP string
	// Must has the services, such as "imap", that must work. Others are left
	// out with a warning if their address is in use.
	Must map[string]bool
	// Listen accepts direct TCP connections, and Connect has addresses of
	// devices by name.
	Listen  string
	Connect map[string]string
	Log     *slog.Logger
	// Changed, if set, is called when State would be different. It must return
	// quickly, and may be called at any time until Stop returns.
	Changed func()
	// Notify, if set, shows a notification. Without it, those of other devices
	// are refused.
	Notify func(Note)
	// Show, if set, brings the window to the front.
	Show func()
	// Networks replaces the device's own list of its addresses. Android does not
	// let programs ask for it.
	Networks func() []netip.Prefix
}

// Defaults has everything on.
func Defaults() Options {
	return Options{Tor: true, LAN: true, Fetch: true, DAV: DefaultDAV, LDAP: DefaultLDAP, IMAP: DefaultIMAP, SMTP: DefaultSMTP}
}

// App is a running program.
type App struct {
	Profile *profile.Profile

	o      Options
	log    *slog.Logger
	ctx    context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup
	node   *link.Node
	lan    *lan.Service
	files  *store.Store
	folder disk.FS
	group  *group.Group
	closer []func()

	listening net.Addr // for Options.Listen

	mu       sync.Mutex
	err      error // why it stopped by itself
	services []Service
	tor      TorState
	torReady link.Transport // nil until it is
	pair     pairState
	kept     map[string]bool // devices that keepOne runs for, by transport
	rules    rules
	open     map[string]*openTunnel // by Listen
}

// Start runs a profile until Stop.
func Start(p *profile.Profile, o Options) (_ *App, err error) {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	a := &App{Profile: p, o: o, log: o.Log, kept: map[string]bool{}, open: map[string]*openTunnel{}}
	a.ctx, a.stop = context.WithCancel(context.Background())
	defer func() {
		if err != nil {
			a.Stop()
		}
	}()
	unlock, err := p.Lock()
	if err != nil {
		return nil, err
	}
	a.closer = append(a.closer, func() { unlock() })
	if err := p.Load(rulesFile, &a.rules); err != nil {
		return nil, err
	}
	signer, err := p.Signer()
	if err != nil {
		return nil, err
	}
	a.node = &link.Node{
		Signer: signer, Trusted: p.Trusted, Log: a.log,
		Services: map[string]link.Handler{pingService: servePing},
	}
	a.lan = &lan.Service{Node: a.node, Log: a.log, Networks: o.Networks}
	a.node.Services[notifyService] = a.receiveNote
	a.node.Services[tunnel.Name] = tunnel.Handler(a.ctx, a.mayReach, a.log)
	if o.LAN {
		a.node.Services[lan.Name] = a.lan.Handle
	}
	a.files, err = store.Open(p.Dir, p.ID, store.Options{Log: a.log, Merge: store.Mergers{pim.Merger{}, mail.Merger{}}})
	if err != nil {
		return nil, err
	}
	a.closer = append(a.closer, func() { a.files.Close() })
	if a.folder, err = disk.Plain(a.files.Folder()); err != nil {
		return nil, err
	}
	a.closer = append(a.closer, func() { a.folder.Close() })
	a.group = &group.Group{Files: a.files, Profile: p, Log: a.log, Changed: a.devicesChanged}
	syncer := &filesync.Service{Node: a.node, Store: a.files, Log: a.log}
	syncer.Register()
	a.log.Info("syncing", "folder", a.files.Folder())
	a.node.OnLink = func(l *link.Link) {
		a.changed()
		a.wg.Go(func() {
			select {
			case <-l.Done():
				a.changed()
			case <-a.ctx.Done():
			}
		})
		syncer.OnLink(a.ctx, l)
		ping(l, a.log)
		if o.LAN && l.Via == "tor" {
			a.lan.Keep(a.ctx, l)
		}
	}

	t := &tcp.Transport{ListenAddr: o.Listen}
	peers, err := p.Peers()
	if err != nil {
		return nil, err
	}
	for name, addr := range o.Connect {
		found := false
		for _, q := range peers {
			if q.Name == name {
				t.SetAddr(q.ID, addr)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("-connect: no trusted device is named %q", name)
		}
	}
	a.wg.Go(func() {
		if err := syncer.Run(a.ctx); err != nil && a.ctx.Err() == nil {
			a.log.Error("sync stopped", "err", err)
			a.mu.Lock()
			a.err = err
			a.mu.Unlock()
			a.stop()
		}
	})
	a.wg.Go(func() { a.group.Run(a.ctx) })
	a.wg.Go(a.watchFiles)
	a.serveControl()
	if err := a.startServices(); err != nil {
		return nil, err
	}
	a.startTunnels()
	if o.Listen != "" {
		ln, err := t.Listen(a.ctx)
		if err != nil {
			return nil, err
		}
		a.listening = ln.Addr()
		a.log.Info("listening", "addr", ln.Addr())
		a.wg.Go(func() { a.node.Serve(a.ctx, t.Name(), ln) })
	}
	if len(o.Connect) > 0 {
		a.wg.Go(func() { a.keepLinked(t, func(q profile.Peer) bool { return o.Connect[q.Name] != "" }) })
	}
	if o.Tor {
		// Tor is slow to start, so nothing else waits for it.
		a.setTor(TorState{Text: "Starting"})
		tr, err := tor.Open(filepath.Join(p.State, "tor"), p.Key)
		if err != nil {
			return nil, err
		}
		a.closer = append(a.closer, func() { tr.Close() })
		a.wg.Go(func() {
			if err := a.runTor(tr); err != nil && a.ctx.Err() == nil {
				a.log.Error("tor stopped", "err", err)
				a.setTor(TorState{Problem: err.Error()})
			}
		})
	}
	return a, nil
}

// Stop ends everything and waits for it.
func (a *App) Stop() error {
	a.stop()
	if a.node != nil {
		for _, l := range a.node.Links() {
			l.Close()
		}
	}
	a.wg.Wait()
	for i := len(a.closer) - 1; i >= 0; i-- {
		a.closer[i]()
	}
	a.closer = nil
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.err
}

// Done is closed when it ended, also if that was because of a problem.
func (a *App) Done() <-chan struct{} { return a.ctx.Done() }

func (a *App) changed() {
	if a.o.Changed != nil && a.ctx.Err() == nil {
		a.o.Changed()
	}
}

// watchFiles tells about changes to what State shows from files.
func (a *App) watchFiles() {
	held := 0
	for {
		now := a.held()
		if now > held && a.o.Notify != nil {
			a.o.Notify(Note{ID: "held", Title: "Mail is waiting for you", Text: "Choose the account to send it with."})
		}
		held = now
		c := a.files.Changed()
		select {
		case <-a.ctx.Done():
			return
		case <-c:
		}
		sleep(a.ctx, 200*time.Millisecond) // more often follows
		a.changed()
	}
}

// devicesChanged ends links to devices that are no longer trusted.
func (a *App) devicesChanged() {
	for _, l := range a.node.Links() {
		if !a.Profile.Trusted(l.Peer) {
			l.Close()
		}
	}
	a.forgetRemoved()
	a.changed()
}

func (a *App) startServices() error {
	pass, err := a.Profile.AppPassword()
	if err != nil {
		return err
	}
	var cert tls.Certificate
	if a.o.TLS {
		if cert, err = localtls.Load(a.Profile.Dir); err != nil {
			return err
		}
	}
	// start starts a service for programs on this device.
	start := func(name, addr string, serve func(net.Listener)) error {
		if addr == "" {
			return nil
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
		var sec net.Listener
		if a.o.TLS {
			to := *ln.Addr().(*net.TCPAddr)
			to.Port += TLSOffset
			if sec, err = listenLocal(to.String()); err != nil {
				ln.Close()
				return fmt.Errorf("-tls: %w", err)
			}
			a.log.Info("ready for programs", "service", name+" with TLS", "addr", sec.Addr())
			s.TLS = sec.Addr().String()
			a.wg.Go(func() {
				if err := localtls.Forward(a.ctx, sec, cert, s.Addr); err != nil {
					a.log.Error("TLS stopped", "service", name, "err", err)
				}
			})
		}
		a.addService(s)
		a.wg.Go(func() { serve(ln) })
		return nil
	}
	sender := &send.Sender{
		Files: a.files, Self: a.Profile.ID, Log: a.log,
		Sign: func(message []byte) ([]byte, error) { return sign.Sign(message, a.Profile.Key) },
		Name: func(id identity.ID) string { return DeviceName(a.Profile, id) },
	}
	a.wg.Go(func() { sender.Run(a.ctx) })
	err = errors.Join(
		start("smtp", a.o.SMTP, func(ln net.Listener) {
			defer context.AfterFunc(a.ctx, func() { ln.Close() })()
			if err := sender.Serve(ln, moxserver.User, pass); err != nil && a.ctx.Err() == nil {
				a.log.Error("accepting mail stopped", "err", err)
			}
		}),
		start("dav", a.o.DAV, func(ln net.Listener) {
			serveDAV(a.ctx, ln, (&dav.Server{Store: a.files, Log: a.log}).Handler(pass), a.log)
		}),
		start("ldap", a.o.LDAP, func(ln net.Listener) {
			if err := (&ldap.Server{Store: a.files}).Serve(ln, pass, a.ctx.Done()); err != nil {
				a.log.Error("ldap stopped", "err", err)
			}
		}),
		start("imap", a.o.IMAP, func(ln net.Listener) {
			if err := serveMail(a.ctx, ln, a.Profile, a.files, pass, a.log); err != nil {
				a.log.Error("mail stopped", "err", err)
			}
		}),
	)
	if err != nil || !a.o.Fetch {
		return err
	}
	progress, err := disk.Plain(filepath.Join(a.Profile.Dir, "sync"))
	if err != nil {
		return err
	}
	a.closer = append(a.closer, func() { progress.Close() })
	a.wg.Go(func() { (&fetch.Fetcher{Files: a.files, Progress: progress, Log: a.log}).Run(a.ctx) })
	return nil
}

func (a *App) addService(s Service) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.services = append(a.services, s)
}

func (a *App) setTor(s TorState) {
	a.mu.Lock()
	same := a.tor == s
	a.tor = s
	a.mu.Unlock()
	if !same {
		a.changed()
	}
}

func (a *App) runTor(tr *tor.Transport) error {
	last := -1
	err := tr.Bootstrap(a.ctx, func(s tor.Status) {
		if s.Progress != last {
			last = s.Progress
			a.log.Info("tor starting", "percent", s.Progress, "status", s.Summary, "problem", s.Problem)
			a.setTor(TorState{Percent: int(s.Progress), Text: s.Summary, Problem: s.Problem})
		}
	})
	if err != nil {
		return err
	}
	ln, err := tr.Listen(a.ctx)
	if err != nil {
		return err
	}
	a.log.Info("tor ready", "address", a.Profile.ID.Onion())
	a.mu.Lock()
	a.torReady = tr
	a.mu.Unlock()
	a.setTor(TorState{Ready: true, Percent: 100})
	a.wg.Go(func() { a.keepLinked(tr, func(profile.Peer) bool { return true }) })
	return a.node.Serve(a.ctx, tr.Name(), ln)
}

// keepLinked links to trusted devices, also ones added later.
func (a *App) keepLinked(t link.Transport, want func(profile.Peer) bool) {
	for {
		peers, err := a.Profile.Peers()
		if err != nil {
			a.log.Error("cannot read trusted devices", "err", err)
		}
		for _, q := range peers {
			key := t.Name() + " " + q.ID.Onion()
			a.mu.Lock()
			start := want(q) && !a.kept[key]
			if start {
				a.kept[key] = true
			}
			a.mu.Unlock()
			if start {
				a.wg.Go(func() { keepOne(a.ctx, a.node, t, a.log.With("name", q.Name, "via", t.Name()), q.ID) })
			}
		}
		if !sleep(a.ctx, 5*time.Second) {
			return
		}
	}
}

// DeviceName is how a device is shown.
func DeviceName(p *profile.Profile, id identity.ID) string {
	switch id {
	case identity.ID{}:
		return "the device it was written on"
	case p.ID:
		return "this device"
	}
	peers, _ := p.Peers()
	for _, q := range peers {
		if q.ID == id && q.Name != "" {
			return q.Name
		}
	}
	return "unknown device " + id.Fingerprint()
}

// held counts the messages that wait for the user.
func (a *App) held() (n int) {
	accounts := account.All(a.files, func(string, error) {})
	for _, e := range send.List(a.files) {
		if !e.Answer.Drop && e.Plan(accounts).Ask != "" {
			n++
		}
	}
	return n
}
