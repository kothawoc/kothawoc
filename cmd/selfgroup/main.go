// Command selfgroup links devices that trust each other and keeps the
// files in their "self" folders the same.
package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"selfgroup/dav"
	"selfgroup/disk"
	"selfgroup/filesync"
	"selfgroup/identity"
	"selfgroup/lan"
	"selfgroup/ldap"
	"selfgroup/link"
	"selfgroup/localtls"
	"selfgroup/mail"
	"selfgroup/mail/fetch"
	"selfgroup/mail/moxserver"
	"selfgroup/mail/send"
	"selfgroup/mail/sign"
	"selfgroup/pim"
	"selfgroup/profile"
	"selfgroup/store"
	"selfgroup/transport/tcp"
	"selfgroup/transport/tor"
)

const usage = `usage: selfgroup [-profile DIR] COMMAND

  id                     show this device's public key and onion address
  trust 'KEY' [NAME]     trust another device, using the key its "id" shows
  peers                  list trusted devices
  apps                   show how mail, calendar and contact programs can connect
  tls                    show the certificate for programs that insist on
                         encryption (see run -tls), and how to trust it
  mail                   list the mail accounts
  mail add [options] NAME USER [HOST[:PORT]]
                         add an account; asks for the password. Mail is fetched
                         from HOST, where nothing is changed or deleted. The
                         account and its password are synced to your devices,
                         unencrypted
      -smtp HOST[:PORT]  send with this account, through this server
      -address ADDRESS   which From address to use it for (repeatable; default
                         USER). *@DOMAIN stands for all in a domain
      -unsigned          do not sign its mail with the device key
      -pop3              use POP3 instead of IMAP
      -starttls          start unencrypted, then switch to TLS. This is
                         the default for ports 143 and 587
      -plain             no encryption, only for 127.0.0.1
      -folder REMOTE[=LOCAL]
                         fetch this folder (repeatable, IMAP; default INBOX)
  mail check NAME        log in and list the folders; fetch and send nothing
  mail remove NAME       forget an account; mail that was fetched stays
  mail via DEVICE [NAME...]
                         always send from one device: "this", "any" (where it
                         was written) or a name that peers shows
  mail outbox            list mail that is not sent yet
  mail send [-always] ID NAME
                         send held mail with this account; -always uses it for
                         that From address from now on
  mail drop ID           do not send it
  mail verify [FILE]     show which device signed a message
  run [options]          stay connected to trusted devices and sync the
                         "self" folder in the profile
      -tor=false         do not use Tor
      -lan=false         do not move to the local network when possible
      -smtp HOST:PORT    where mail programs send, on this device only
                         (default 127.0.0.1:5587, "" for none)
      -dav HOST:PORT     where calendar and contact programs connect, on this
                         device only (default 127.0.0.1:5233, "" for none)
      -ldap HOST:PORT    where programs can look up contacts with LDAP, on this
                         device only (default 127.0.0.1:5389, "" for none)
      -imap HOST:PORT    where mail programs connect, on this device only
                         (default 127.0.0.1:5143, "" for none)
      -tls               also accept encrypted connections from programs, at
                         each of these ports plus 10000, such as 15143
      -fetch=false       do not fetch mail on this device
      -listen HOST:PORT  also accept direct TCP connections
      -connect NAME=HOST:PORT
                         also reach a device directly over TCP (repeatable)
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "selfgroup:", err)
		os.Exit(1)
	}
}

func defaultProfile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "profile"
	}
	return filepath.Join(dir, "selfgroup", "default")
}

func run(args []string) error {
	top := flag.NewFlagSet("selfgroup", flag.ExitOnError)
	top.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	dir := top.String("profile", defaultProfile(), "profile folder")
	top.Parse(args)
	args = top.Args()
	if len(args) == 0 {
		top.Usage()
		os.Exit(2)
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "id", "trust", "peers", "apps", "tls", "mail", "run":
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
	p, err := profile.Open(*dir)
	if err != nil {
		return err
	}
	switch cmd {
	case "id":
		fmt.Println(p.ID)
		fmt.Println(p.ID.Onion())
	case "trust":
		if len(args) == 0 {
			return errors.New("trust needs a key")
		}
		peer, err := profile.ParsePeer(strings.Join(args, " "))
		if err != nil {
			return err
		}
		return p.Trust(peer)
	case "peers":
		peers, err := p.Peers()
		if err != nil {
			return err
		}
		for _, q := range peers {
			fmt.Printf("%s\t%s\t%s\n", q.Name, q.ID.Fingerprint(), q.ID.Onion())
		}
	case "apps":
		pass, err := p.AppPassword()
		if err != nil {
			return err
		}
		fmt.Printf(`Mail (both without encryption, as it stays on this device)
  incoming   %s (IMAP)
  outgoing   %s (SMTP)
  user       %s
Calendars, todos, notes and contacts (CalDAV and CardDAV)
  address    http://%s/
  user       %s
Contacts, to look up or delete (LDAP)
  address    ldap://%s/
  base DN    %s
  bind DN    %s
The addresses may differ if run was given -imap, -smtp, -dav or -ldap.
For programs that insist on encryption, start run with -tls and add 10000 to
the port. Use SSL/TLS (not STARTTLS), https:// or ldaps://. See selfgroup tls.

password     %s
`, defaultIMAP, defaultSMTP, moxserver.User, defaultDAV, dav.User, defaultLDAP, ldap.Base, ldap.User, pass)
	case "tls":
		return showCertificate(p.Dir)
	case "mail":
		return mailCommand(p, args)
	case "run":
		return daemon(p, args)
	}
	return nil
}

func daemon(p *profile.Profile, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	useTor := fs.Bool("tor", true, "use Tor")
	useLAN := fs.Bool("lan", true, "link directly on the local network when possible")
	davAddr := fs.String("dav", defaultDAV, "local address for calendar and contact programs")
	ldapAddr := fs.String("ldap", defaultLDAP, "local address for looking up contacts")
	imapAddr := fs.String("imap", defaultIMAP, "local address for mail programs")
	smtpAddr := fs.String("smtp", defaultSMTP, "local address for sending mail")
	useTLS := fs.Bool("tls", false, "also accept encrypted connections from programs")
	fetching := fs.Bool("fetch", true, "fetch mail from other accounts")
	listen := fs.String("listen", "", "TCP address to accept direct connections on")
	addrs := map[string]string{}
	fs.Func("connect", "NAME=HOST:PORT", func(s string) error {
		name, addr, ok := strings.Cut(s, "=")
		if !ok {
			return errors.New("expected NAME=HOST:PORT")
		}
		addrs[name] = addr
		return nil
	})
	fs.Parse(args)
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	unlock, err := p.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	signer, err := p.Signer()
	if err != nil {
		return err
	}
	peers, err := p.Peers()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(log) // the LDAP library uses the standard log
	node := &link.Node{
		Signer:   signer,
		Trusted:  p.Trusted,
		Log:      log,
		Services: map[string]link.Handler{pingService: servePing},
	}
	direct := &lan.Service{Node: node, Log: log}
	if *useLAN {
		node.Services[lan.Name] = direct.Handle
	}
	files, err := store.Open(p.Dir, p.ID, store.Options{Log: log, Merge: store.Mergers{pim.Merger{}, mail.Merger{}}})
	if err != nil {
		return err
	}
	defer files.Close()
	syncer := &filesync.Service{Node: node, Store: files, Log: log}
	syncer.Register()
	log.Info("syncing", "folder", files.Folder())
	node.OnLink = func(l *link.Link) {
		syncer.OnLink(ctx, l)
		ping(l, log)
		if *useLAN && l.Via == "tor" {
			direct.Keep(ctx, l)
		}
	}

	t := &tcp.Transport{ListenAddr: *listen}
	for name, addr := range addrs {
		found := false
		for _, q := range peers {
			if q.Name == name {
				t.SetAddr(q.ID, addr)
				found = true
			}
		}
		if !found {
			return fmt.Errorf("-connect: no trusted device is named %q", name)
		}
	}

	var wg sync.WaitGroup
	defer wg.Wait()
	defer stop() // runs before wg.Wait, also when returning an error
	wg.Go(func() {
		if err := syncer.Run(ctx); err != nil && ctx.Err() == nil {
			log.Error("sync stopped", "err", err)
			stop()
		}
	})
	pass, err := p.AppPassword()
	if err != nil {
		return err
	}
	var cert tls.Certificate
	if *useTLS {
		if cert, err = localtls.Load(p.Dir); err != nil {
			return err
		}
	}
	// forPrograms starts a service for programs on this device.
	forPrograms := func(option, addr string, serve func(net.Listener)) error {
		if addr == "" {
			return nil
		}
		chosen := false
		fs.Visit(func(f *flag.Flag) { chosen = chosen || f.Name == option })
		ln, err := listenLocal(addr)
		if err != nil {
			if chosen {
				return fmt.Errorf("-%s: %w", option, err)
			}
			// Such as another profile running.
			log.Warn("not available to programs, choose another address with -"+option, "err", err)
			return nil
		}
		log.Info("ready for programs", "service", option, "addr", ln.Addr())
		wg.Go(func() { serve(ln) })
		if !*useTLS {
			return nil
		}
		a := *ln.Addr().(*net.TCPAddr)
		to := a.String()
		a.Port += tlsOffset
		sec, err := listenLocal(a.String())
		if err != nil {
			return fmt.Errorf("-tls: %w", err)
		}
		log.Info("ready for programs", "service", option+" with TLS", "addr", sec.Addr())
		wg.Go(func() {
			if err := localtls.Forward(ctx, sec, cert, to); err != nil {
				log.Error("TLS stopped", "service", option, "err", err)
			}
		})
		return nil
	}
	sender := &send.Sender{
		Files: files, Self: p.ID, Log: log,
		Sign: func(message []byte) ([]byte, error) { return sign.Sign(message, p.Key) },
		Name: func(id identity.ID) string { return deviceName(p, id) },
	}
	wg.Go(func() { sender.Run(ctx) })
	err = errors.Join(
		forPrograms("smtp", *smtpAddr, func(ln net.Listener) {
			defer context.AfterFunc(ctx, func() { ln.Close() })()
			if err := sender.Serve(ln, moxserver.User, pass); err != nil && ctx.Err() == nil {
				log.Error("accepting mail stopped", "err", err)
			}
		}),
		forPrograms("dav", *davAddr, func(ln net.Listener) {
			serveDAV(ctx, ln, (&dav.Server{Store: files, Log: log}).Handler(pass), log)
		}),
		forPrograms("ldap", *ldapAddr, func(ln net.Listener) {
			if err := (&ldap.Server{Store: files}).Serve(ln, pass, ctx.Done()); err != nil {
				log.Error("ldap stopped", "err", err)
			}
		}),
		forPrograms("imap", *imapAddr, func(ln net.Listener) {
			if err := serveMail(ctx, ln, p, files, pass, log); err != nil {
				log.Error("mail stopped", "err", err)
			}
		}),
	)
	if err != nil {
		return err
	}
	if *fetching {
		progress, err := disk.Plain(filepath.Join(p.Dir, "sync"))
		if err != nil {
			return err
		}
		defer progress.Close()
		done := make(chan struct{})
		wg.Go(func() {
			defer close(done)
			(&fetch.Fetcher{Files: files, Progress: progress, Log: log}).Run(ctx)
		})
		defer func() { stop(); <-done }()
	}
	if *listen != "" {
		ln, err := t.Listen(ctx)
		if err != nil {
			return err
		}
		log.Info("listening", "addr", ln.Addr())
		wg.Go(func() { node.Serve(ctx, t.Name(), ln) })
	}
	if len(addrs) > 0 {
		wg.Go(func() {
			keepLinked(ctx, node, t, log, func(q profile.Peer) bool { return addrs[q.Name] != "" }, p)
		})
	}
	if *useTor {
		tr, err := tor.Open(filepath.Join(p.Dir, "tor"), p.Key)
		if err != nil {
			return err
		}
		defer tr.Close()
		// Tor is slow to start, so nothing else waits for it.
		wg.Go(func() {
			if err := runTor(ctx, node, tr, p, log); err != nil && ctx.Err() == nil {
				log.Error("tor stopped", "err", err)
			}
		})
	}
	<-ctx.Done()
	return nil
}

const (
	defaultDAV  = "127.0.0.1:5233"
	defaultLDAP = "127.0.0.1:5389"
	defaultIMAP = "127.0.0.1:5143"
	defaultSMTP = "127.0.0.1:5587"
	tlsOffset   = 10000 // from the port without encryption
)

func showCertificate(dir string) error {
	cert, err := localtls.Load(dir)
	if err != nil {
		return err
	}
	fmt.Printf(`It is used when run is started with -tls. It is only valid for this device
(localhost, 127.0.0.1 and ::1) until %s.
fingerprint  %s (SHA-256)
to trust     %s

Programs may ask whether to accept it: compare the fingerprint. For those that
do not ask, add the file "to trust" in their settings under authorities. Or let
the whole system trust it, on Debian and Ubuntu with:

  sudo cp '%[3]s' /usr/local/share/ca-certificates/selfgroup.crt
  sudo update-ca-certificates

To undo that, delete the copy and run the second command again.
`, cert.Leaf.NotAfter.Format("2006-01-02"), strings.ReplaceAll(fmt.Sprintf("% X", sha256.Sum256(cert.Certificate[0])), " ", ":"), filepath.Join(dir, localtls.CAFile))
	return nil
}

// listenLocal only accepts addresses that other devices cannot reach, because
// the password is sent unencrypted.
func listenLocal(addr string) (net.Listener, error) {
	a, err := net.ResolveTCPAddr("tcp", addr)
	if err != nil {
		return nil, err
	}
	if !a.IP.IsLoopback() {
		return nil, fmt.Errorf("%s can be reached by other devices, use 127.0.0.1", addr)
	}
	return net.ListenTCP("tcp", a)
}

// serveMail runs the local mail server. Its folder is only a copy of the synced
// mail, and is filled again if it is deleted.
func serveMail(ctx context.Context, ln net.Listener, p *profile.Profile, files *store.Store, pass string, log *slog.Logger) error {
	addr := ln.Addr().(*net.TCPAddr)
	ln.Close() // the mail server opens it itself
	server, err := moxserver.Open(filepath.Join(p.Dir, "mailserver"), addr, pass)
	if err != nil {
		return err
	}
	defer server.Close()
	fp := sha256.Sum256(p.ID[:])
	sync := &mail.Syncer{Files: files, Server: server, Device: hex.EncodeToString(fp[:4]), Log: log}
	// Programs can connect once everything is there.
	for {
		if err = files.Scan(ctx); err == nil {
			err = sync.Sync()
		}
		if err == nil {
			break
		}
		if ctx.Err() == nil {
			log.Error("mail not ready, will try again", "err", err)
		}
		if !sleep(ctx, 10*time.Second) {
			return nil
		}
	}
	server.Serve()
	log.Info("mail ready", "addr", addr)
	sync.Run(ctx)
	return nil
}

func serveDAV(ctx context.Context, ln net.Listener, h http.Handler, log *slog.Logger) {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(end)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		log.Error("calendars and contacts stopped", "err", err)
		return
	}
	<-done
}

func runTor(ctx context.Context, node *link.Node, tr *tor.Transport, p *profile.Profile, log *slog.Logger) error {
	last := -1
	err := tr.Bootstrap(ctx, func(s tor.Status) {
		if s.Progress != last {
			last = s.Progress
			log.Info("tor starting", "percent", s.Progress, "status", s.Summary, "problem", s.Problem)
		}
	})
	if err != nil {
		return err
	}
	ln, err := tr.Listen(ctx)
	if err != nil {
		return err
	}
	log.Info("tor ready", "address", p.ID.Onion())
	go keepLinked(ctx, node, tr, log, func(profile.Peer) bool { return true }, p)
	return node.Serve(ctx, tr.Name(), ln)
}

// keepLinked keeps trying to link to every trusted device that want accepts,
// including ones added while running.
func keepLinked(ctx context.Context, node *link.Node, t link.Transport, log *slog.Logger, want func(profile.Peer) bool, p *profile.Profile) {
	started := map[identity.ID]bool{}
	for {
		peers, err := p.Peers()
		if err != nil {
			log.Error("cannot read trusted devices", "err", err)
		}
		for _, q := range peers {
			if want(q) && !started[q.ID] {
				started[q.ID] = true
				go keepOne(ctx, node, t, log.With("name", q.Name, "via", t.Name()), q.ID)
			}
		}
		if !sleep(ctx, 5*time.Second) {
			return
		}
	}
}

// connectTimeout covers one whole attempt. Tor often needs 30 seconds or more
// just to build the circuits, so giving up early would only start that again.
const connectTimeout = 5 * time.Minute

func keepOne(ctx context.Context, node *link.Node, t link.Transport, log *slog.Logger, peer identity.ID) {
	const first, most = 2 * time.Second, 2 * time.Minute
	wait := first
	for ctx.Err() == nil {
		if node.Linked(peer, t.Name()) || !node.Trusted(peer) {
			wait = first
			sleep(ctx, first)
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, connectTimeout)
		_, err := node.Connect(dctx, t, peer)
		cancel()
		if err == nil || errors.Is(err, link.ErrDuplicate) {
			continue
		}
		if ctx.Err() == nil {
			log.Info("not reachable yet, will keep trying", "retry", wait, "err", err)
		}
		// The random part stops two devices retrying in step.
		sleep(ctx, wait+rand.N(wait/2))
		wait = min(wait*2, most)
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// The ping service sends back what it receives. It shows that either side can
// open a channel.
const pingService = "ping@selfgroup.v1"

func servePing(_ *link.Link, ch link.Channel, _ []byte) {
	io.Copy(ch, io.LimitReader(ch, 1024))
}

func ping(l *link.Link, log *slog.Logger) {
	log = log.With("peer", l.Peer.Fingerprint(), "via", l.Via)
	start := time.Now()
	ch, err := l.Open(pingService, nil)
	if err != nil {
		select {
		case <-l.Done(): // ended, often because it was a duplicate
		case <-time.After(time.Second):
			log.Warn("ping failed", "err", err)
		}
		return
	}
	defer ch.Close()
	const msg = "ping"
	ch.Write([]byte(msg))
	ch.CloseWrite()
	if b, err := io.ReadAll(io.LimitReader(ch, 1024)); err != nil || string(b) != msg {
		log.Warn("ping failed", "got", string(b), "err", err)
		return
	}
	log.Info("ping answered", "took", time.Since(start).Round(time.Millisecond))
}
