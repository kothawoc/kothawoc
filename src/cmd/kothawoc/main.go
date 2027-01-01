// Command kothawoc links devices that trust each other and keeps the
// files in their "self" folders the same.
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/skip2/go-qrcode"

	"kothawoc/app"
	"kothawoc/chat"
	"kothawoc/clipboard"
	"kothawoc/dav"
	"kothawoc/ldap"
	"kothawoc/localtls"
	"kothawoc/mail/moxserver"
	"kothawoc/media"
	"kothawoc/nntp"
	"kothawoc/notes"
	"kothawoc/profile"
	"kothawoc/remote"
	"kothawoc/sound"
	"kothawoc/vault"
	"kothawoc/xmpp"
)

const usage = `usage: kothawoc [-profile DIR] [-key-file FILE] COMMAND

  id                     show this device's public key and onion address
  name [NAME]            show or change what other devices call this one
  pair                   show a QR code for another device to scan (*)
  pair CODE              pair with the device that shows this code (*)
  remove NAME            stop trusting a device, on all your devices (*). It keeps
                         the files it already has
  me                     show your card, by which other people know you (*)
  me create|rename NAME  make it, or change the name on it (*)
  me fields [FIELD...]   what else others see of your contact: photo nickname tel
                         email adr bday url org note (*)
  me mail tell|learn on|off
                         whether your signed mail says who you are, and whether
                         people who write to you are remembered from theirs (*)
  me order DEVICE...     which of your devices others should try first (*)
  me key DEVICE on|off   whether that device can add devices and remove lost ones (*)
  me confirm|refuse DEVICE
                         answer a device that asks to add or remove one (*)
  me backup              show a code to keep on paper, for when those are lost (*)
  me restore CODE        use it (*)
  me card                write your card, to send to somebody (*)
  me leave               use the card of your other devices instead of this one's (*)
  friend                 list the people in your address books (*)
  friend code [CODE]     show a code for somebody to read, or use theirs (*)
  friend ask GROUP POST [TEXT]
                         ask who wrote a post to connect; it goes through friends (*)
  friend accept|refuse NAME
                         answer somebody who has asked you (*)
  friend add FILE        put a card that was sent to you into the address book (*)
  friend shares NAME     what you share with each other (*)
  friend share NAME CALENDAR|BOOK busy|read|full|off
                         let somebody see a calendar or address book: only when
                         you are busy, all of it, or also change it (*)
  friend show|hide NAME CALENDAR|BOOK
                         whether one that they share is among yours (*)
  friend mail NAME direct|only|never
                         how mail to them goes: straight to their devices if
                         possible, only so, or always through the provider (*)
  friend address NAME ADDRESS on|off
                         whether an address on their card is really theirs (*)
  friend known           people known from signed mail (*)
  friend meet|forget NAME-OR-ADDRESS
                         put one of them into the address book, or not (*)
  friend connect|disconnect NAME
                         connect directly, once they have done the same (*)
  talk NAME [TEXT...]    show the conversation with somebody, or write in it (*)
  group                  list your groups; "group browse" those of friends too (*)
  group create public|private TITLE [MEMBER...]
                         make one (*)
  group members GROUP [NAME...]
                         say who is in a private group of yours, besides you (*)
  group subscribe|leave|remove|read GROUP
                         "remove" deletes your own group for everyone (*)
  group carry GROUP DEVICE on|off [DAYS]
                         which of your devices has it, and how long it keeps
                         posts: 0 as the owner says, -1 for good (*)
  group space [MB]       how much all groups may take on this device (*)
  group post GROUP TEXT  write in it; "-" as TEXT reads the standard input (*)
  group reply GROUP POST TEXT
  group delete GROUP POST
                         POST is what "group show" writes before it (*)
  group show [GROUP]     show the newest posts, of all subscribed groups without GROUP (*)
  notify [-to DEVICE] TITLE [TEXT]
                         show a notification on one of your devices, or on all.
                         Those that are away show it if they connect within 3 days (*)
  send DEVICE FILE...    give files to a device, which puts them with its downloads (*)
  clipboard DEVICE send|on|off
                         send the clipboard to a device; or always, by itself, once it is on at both (*)
  control DEVICE on|off  let a device use the pointer and keyboard of this one (*)
  beside DEVICE left|right|above|below|off
                         use the mouse and keyboard of this one there too, by going over that edge of the screen (*)
  call DEVICE NUMBER|answer|reject|mute|end
                         make a call with a phone, or do that with the one it has now (*)
  texts DEVICE [THREAD]  show the text messages on a phone: the latest of each
                         thread, or those of one (*)
  texts DEVICE on|off    let a device read those on this phone (*)
  text DEVICE NUMBER TEXT
                         send a text message with a phone (*)
  people NAME            look for a number in the address books (*)
  find DEVICE [stop]     make a phone ring, to find it (*)
  notifications DEVICE [dismiss N | reply N TEXT | press N BUTTON]
                         list those of the apps on a phone, or do that with one (*)
  media DEVICE [on|off | play | next | previous | volume PERCENT | jump MIN:SEC |
      speaker [NAME] | loud PERCENT | silent | heard]
                         show or control what plays on a device; "on" lets it do so here (*)
  commands [add NAME LINE | remove NAME | allow DEVICE | deny DEVICE]
                         what other devices may run here, by name (*)
  do DEVICE [NAME]       run such a command on a device, or list them (*)
  sound DEVICE play|give|stop|allow|deny
                         play its sound here, or that of this device there; or let it do so when it wants (*)
  sound quiet on|off     keep this device silent while its sound plays on another (*)
  mute DEVICE            do not show those of a device here (*); see unmute
  tunnel                 list tunnels, and what other devices may reach (*)
  tunnel allow ADDRESS DEVICE|all
                         let a device, or all of yours, reach an address through
                         this one, such as 8080 here, printer.lan:631 or udp:53 (*)
  tunnel deny ADDRESS [DEVICE]
                         take that back (*)
  tunnel add PORT DEVICE ADDRESS
                         make an address that DEVICE allows available at a port
                         on this one, for all programs here (*)
  tunnel remove PORT     (*)
  feature                list what this device does, and what is switched off
  port                   list the ports for programs on this device
  port NAME PORT [PORT]  use another one, and another for encrypted connections;
                         "default" for the usual ones
  feature NAME... on|off switch features, now and for later starts. For a server
                         that only stores files: feature imap smtp dav ldap nntp
                         matrix xmpp fetch off
  skip                   show the synced folders and what is left out here (*)
  skip add FOLDER...     do not keep these folders on this device. Files that are
                         here are removed once another device has them (*)
  skip remove FOLDER...  keep them here again (*)
  skip larger MB|off     do not fetch files over this size (*)
  skip list [FOLDER]     what your devices have and this one leaves out (*)
  skip fetch PATH        keep one of these files or folders here all the same (*)
  skip unfetch PATH      no longer, or remove a single file here only. It goes once
                         another device has it (*)
  calendars              list the calendars (*). They also hold tasks and notes
  calendars add NAME [#COLOUR]
                         make a new one, on all your devices (*)
  calendars rename NAME NEW [#COLOUR]
                         change its name, and its colour (*)
  calendars remove NAME  delete it, with all that is in it (*)
  contacts ...           the same for address books, which have no colour (*)
  deleted                list files that were deleted in the last 30 days and can be
                         brought back, here or on a connected device (*)
  restore PATH...        bring them back, on all devices (*)
  versions [PATH]        list earlier versions of changed files, or of one (*)
  versions PATH NUMBER   make the file that version again, on all devices (*)
  protect                show how keys, passwords and files are protected
  protect on|off         encrypt the device key and passwords with a key in the
                         system's key store (GNOME Keyring, KWallet, ...). The
                         application does this by itself
  code                   make a recovery code, for when the key store is lost.
                         Without a key store, use -key-file FILE: the code is
                         written there, and FILE is needed for every command
  version                show which version this is
  log [old]              show what the application has noted since it was started, or
                         the time before
  start-over             become a new device, if the key store and the recovery code
                         are both lost. What cannot be opened is set aside
  encrypt on|off         also encrypt all files on this device. It needs a
                         recovery code. Other programs can reach the files at
                         http://127.0.0.1:5233/files/ (WebDAV)
  trust 'KEY' [NAME]     trust a device by hand, using the key its "id" shows. It
                         also has to trust this one
  peers                  list trusted devices
  apps                   show how mail, calendar and contact programs can connect
  tls                    show the certificate for programs that insist on
                         encryption (see run -tls), and how to trust it
  mail                   list the mail accounts
  mail add [options] NAME USER [HOST[:PORT]]
                         add an account; asks for the password. Mail is fetched
                         from HOST, where nothing is changed or deleted. The
                         account and its password are synced to your devices
      -smtp HOST[:PORT]  send with this account, through this server
      -address ADDRESS   which From address to use it for (repeatable; default
                         USER). *@DOMAIN stands for all in a domain
      -unsigned          do not sign its mail with the device key
      -only-here         keep the password on this device, see "mail only"
      -pop3              use POP3 instead of IMAP
      -starttls          start unencrypted, then switch to TLS. This is
                         the default for ports 143 and 587
      -plain             no encryption, only for 127.0.0.1
      -days N            fetch only mail of the last N days
      -tor               connect to the servers only through Tor. Some refuse that
      -folder REMOTE[=LOCAL]
                         fetch this folder (repeatable, IMAP; default INBOX)
  mail check NAME        log in and list the folders; fetch and send nothing
  mail remove NAME       forget an account; mail that was fetched stays
  mail via DEVICE [NAME...]
                         always send from one device: "this", "any" (where it
                         was written) or a name that peers shows
  mail only here|everywhere NAME
                         keep the password on this device, which then does all
                         fetching and sending, or sync it to all of them
  mail back on|off NAME  whether reading, moving and deleting mail also happens at
                         the provider. What you delete goes to the trash there
  mail outbox            list mail that is not sent yet
  mail sent              show which way the last messages went (*)
  mail send [-always] ID NAME
                         send held mail with this account; -always uses it for
                         that From address from now on
  mail take ID           send it from this device, if the one that should is off
                         for long; it may go out twice if that one just did
  mail drop ID           do not send it
  mail verify [FILE]     show which device signed a message
  run [options]          stay connected to trusted devices and sync the
                         "self" folder in the profile. Options go before
                         what "feature" has switched
      -tor=false         do not use Tor
      -lan=false         do not move to the local network when possible
      -smtp HOST:PORT    where mail programs send, on this device only
                         (default 127.0.0.1:5587, "" for none)
      -dav HOST:PORT     where calendar and contact programs connect, on this
                         device only (default 127.0.0.1:5233, "" for none)
      -nntp HOST:PORT    where newsreaders can read and write in groups, on this
                         device only
      -matrix HOST:PORT  where Matrix programs can read and write in conversations
                         and groups, on this device only
      -xmpp HOST:PORT    the same for XMPP (Jabber) programs
      -syncthing HOST:PORT
                         a relay for Syncthing, on this device only, to reach
                         your other devices (default none; 127.0.0.1:22067 if
                         switched on with "feature")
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

(*) needs the application or "kothawoc run" to be running on this device
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "kothawoc:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	top := flag.NewFlagSet("kothawoc", flag.ExitOnError)
	top.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	dir := top.String("profile", "", "keep everything in this folder")
	keyFile := top.String("key-file", os.Getenv("KOTHAWOC_KEY_FILE"), "file with the recovery code")
	top.Parse(args)
	args = top.Args()
	if len(args) == 0 {
		top.Usage()
		os.Exit(2)
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "help":
		top.SetOutput(os.Stdout)
		top.Usage()
		return nil
	case "version":
		fmt.Println(app.Version)
		return nil
	case "id", "name", "pair", "remove", "notify", "mute", "unmute", "tunnel", "feature", "port", "trust", "peers", "apps", "tls", "mail", "run", "protect", "code", "encrypt", "log", "skip", "start-over", "deleted", "restore", "versions", "calendars", "contacts", "send", "clipboard", "control", "beside", "call", "find", "notifications", "media", "commands", "do", "sound", "text", "texts", "people", "me", "friend", "talk", "group":
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
	place, err := profile.Default()
	if *dir != "" {
		place, err = profile.At(*dir), nil
	}
	if err != nil {
		return err
	}
	k, file, err := keys(*keyFile, cmd == "run" && *dir == "")
	if err != nil {
		return err
	}
	p, err := profile.OpenWith(place, k)
	if cmd == "start-over" {
		return startOver(place, err)
	}
	if err != nil {
		return err
	}
	switch cmd {
	case "id":
		fmt.Println(p.ID)
		fmt.Println(p.ID.Onion())
	case "name":
		if len(args) == 0 {
			fmt.Println(p.Name())
			return nil
		}
		return p.SetName(strings.Join(args, " "))
	case "pair":
		return pair(p, args)
	case "remove":
		id, err := deviceNamed(p, strings.Join(args, " "))
		if err != nil {
			return err
		}
		return app.Ask(p, app.Request{Do: "device.remove", ID: id.Onion()}, nil)
	case "notify":
		return notify(p, args)
	case "mute", "unmute":
		id, err := deviceNamed(p, strings.Join(args, " "))
		if err != nil {
			return err
		}
		return app.Ask(p, app.Request{Do: "mute", ID: id.Onion(), Yes: cmd == "mute"}, nil)
	case "feature":
		return feature(p, args)
	case "port":
		return port(p, args)
	case "tunnel":
		return tunnels(p, args)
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
		ports, err := app.SavedPorts(p)
		if err != nil {
			return err
		}
		at := func(name string) string { return fmt.Sprintf("127.0.0.1:%d", ports[name].Port) }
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
Groups, for newsreaders (NNTP)
  server     %s
  user       %s
Conversations and groups, for chat programs (Matrix)
  homeserver http://%s
  user       %s
The same, for XMPP (Jabber) programs
  address    %s@%s
  server     %s
Relay for Syncthing, once switched on ("kothawoc feature syncthing on")
  address    relay://%s
The addresses may differ if run was given -imap, -smtp, -dav, -ldap, -nntp,
-matrix, -xmpp or -syncthing.
For programs that insist on encryption, start run with -tls. "kothawoc port"
lists the ports for that. Use SSL/TLS (not STARTTLS), https:// or ldaps://. See kothawoc tls.

password     %s
`, at("imap"), at("smtp"), moxserver.User, at("dav"), dav.User, at("ldap"), ldap.Base, ldap.User, at("nntp"), nntp.User, at("matrix"), chat.User, chat.User, xmpp.Domain, at("xmpp"), at("syncthing"), pass)
	case "tls":
		return showCertificate(p)
	case "mail":
		return mailCommand(p, args)
	case "run":
		return daemon(p, args)
	case "calendars", "contacts":
		return collections(p, cmd, args)
	case "send":
		return sendFiles(p, args)
	case "call":
		return call(p, args)
	case "media":
		return control(p, args)
	case "commands":
		return commands(p, args)
	case "do":
		return do(p, args)
	case "text":
		return text(p, args)
	case "texts":
		return texts(p, args)
	case "people":
		return people(p, args)
	case "me":
		return myself(p, args)
	case "friend":
		return friend(p, args)
	case "group":
		return groups(p, args)
	case "talk":
		return talk(p, args)
	case "sound":
		return soundOf(p, args)
	case "find":
		return find(p, args)
	case "notifications":
		return notifications(p, args)
	case "beside":
		return beside(p, args)
	case "control":
		return allowControl(p, args)
	case "clipboard":
		return shareClipboard(p, args)
	case "deleted":
		return deleted(p)
	case "restore":
		return restore(p, args)
	case "versions":
		return versions(p, args)
	case "skip":
		return skip(p, args)
	case "log":
		return p.ReadLog(os.Stdout, len(args) == 1 && args[0] == "old")
	case "protect":
		return protect(p, args)
	case "code":
		return newCode(p, file)
	case "encrypt":
		return encrypt(p, args, file)
	}
	return nil
}

func daemon(p *profile.Profile, args []string) error {
	o := app.Defaults()
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	fs.BoolVar(&o.Tor, "tor", o.Tor, "use Tor")
	fs.BoolVar(&o.LAN, "lan", o.LAN, "link directly on the local network when possible")
	fs.StringVar(&o.DAV, "dav", o.DAV, "local address for calendar and contact programs")
	fs.StringVar(&o.LDAP, "ldap", o.LDAP, "local address for looking up contacts")
	fs.StringVar(&o.NNTP, "nntp", o.NNTP, "local address for newsreaders")
	fs.StringVar(&o.Matrix, "matrix", o.Matrix, "local address for Matrix programs")
	fs.StringVar(&o.XMPP, "xmpp", o.XMPP, "local address for XMPP programs")
	fs.StringVar(&o.Syncthing, "syncthing", o.Syncthing, "local address of a relay for Syncthing")
	fs.StringVar(&o.IMAP, "imap", o.IMAP, "local address for mail programs")
	fs.StringVar(&o.SMTP, "smtp", o.SMTP, "local address for sending mail")
	fs.BoolVar(&o.TLS, "tls", false, "also accept encrypted connections from programs")
	fs.BoolVar(&o.Fetch, "fetch", o.Fetch, "fetch mail from other accounts")
	fs.StringVar(&o.Listen, "listen", "", "TCP address to accept direct connections on")
	o.Connect, o.Must = map[string]string{}, map[string]bool{}
	fs.Func("connect", "NAME=HOST:PORT", func(s string) error {
		name, addr, ok := strings.Cut(s, "=")
		if !ok {
			return errors.New("expected NAME=HOST:PORT")
		}
		o.Connect[name] = addr
		return nil
	})
	fs.Parse(args)
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	fs.Visit(func(f *flag.Flag) { o.Must[f.Name] = true })
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	o.Notify = notes.Show()
	o.Inbox = app.Downloads()
	o.Battery, o.Run = app.LinuxBattery, app.RunCommand
	if sound.Possible() {
		sound.Tidy()
		o.Record, o.RecordQuiet, o.Play = sound.Record, sound.RecordQuiet, sound.Play
		o.SetSpeaker, o.WatchSpeakers = sound.SetSpeaker, sound.WatchSpeakers
	}
	if media.Possible() {
		o.WatchMedia, o.Media = media.Watch, media.Do
	}
	if remote.Possible() {
		o.Remote, o.Capture = remote.Open, remote.OpenCapture
	}
	if vault.HasSession() {
		o.SetClipboard, o.WatchClipboard, o.GetClipboard = clipboard.Set, clipboard.Watch, clipboard.Get
	}
	o.Log = slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(o.Log) // the LDAP library uses the standard log
	a, err := app.Start(p, o)
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return a.Stop()
		case <-a.Done():
		}
		if !a.Again() {
			return a.Stop()
		}
		if a, err = a.Restart(); err != nil {
			return err
		}
	}
}

// pair shows a code, or uses one, and stays until that is done.
func pair(p *profile.Profile, args []string) error { return pairAs(p, args, "") }

func pairAs(p *profile.Profile, args []string, kind string) error {
	command := "pair"
	if kind == "friend" {
		command = "friend code"
	}
	r := app.Request{Do: "pair.show", Kind: kind}
	if len(args) > 0 {
		r = app.Request{Do: "pair.read", Code: strings.Join(args, ""), Kind: kind}
	}
	if err := app.Ask(p, r, nil); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shown, text := "", ""
	for {
		var s app.State
		if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
			return err
		}
		switch s.Pair.Phase {
		case "show":
			if shown != s.Pair.Code {
				shown = s.Pair.Code
				q, err := qrcode.New(shown, qrcode.Medium)
				if err != nil {
					return err
				}
				fmt.Printf("%s\nScan this with the other device, or type there:\n\n  kothawoc %s %s\n\nIt can be used once, until %s.\n",
					q.ToSmallString(false), command, shown, s.Pair.Expires.Local().Format("15:04"))
				if s.UseTor && !s.Tor.Ready {
					fmt.Println("Tor is still starting. Until it is ready, only devices on the same network can use it.")
				}
			}
		case "join":
			if s.Pair.Text != text {
				text = s.Pair.Text
				fmt.Println(text)
			}
		case "ask":
			if s.Pair.Friend {
				fmt.Printf("\nConnect with %q? They get your card, and none of your files. Type yes: ", s.Pair.Device)
				var answer string
				fmt.Scanln(&answer)
				app.Ask(p, app.Request{Do: "pair.answer", Yes: answer == "yes"}, nil)
				time.Sleep(200 * time.Millisecond)
				break
			}
			fmt.Printf("\n%q is in a group with %d more devices, and so is this one. Pairing joins the two\n"+
				"groups: ALL devices of both then share EVERYTHING. Type JOIN to do that.\nAnything else REJECTS it: ", s.Pair.Device, s.Pair.Others)
			var answer string
			fmt.Scanln(&answer)
			// It fails if the other one was faster and rejected it.
			app.Ask(p, app.Request{Do: "pair.answer", Yes: answer == "JOIN"}, nil)
			time.Sleep(200 * time.Millisecond)
		case "done":
			fmt.Printf("Connected with %q.\n", s.Pair.Device)
			return app.Ask(p, app.Request{Do: "pair.cancel"}, nil)
		case "failed":
			return errors.New(s.Pair.Text)
		default:
			return errors.New("pairing was cancelled")
		}
		select {
		case <-ctx.Done():
			return app.Ask(p, app.Request{Do: "pair.cancel"}, nil)
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func showCertificate(p *profile.Profile) error {
	dir := p.Dir
	cert, err := localtls.Load(dir, p)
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

  sudo cp '%[3]s' /usr/local/share/ca-certificates/kothawoc.crt
  sudo update-ca-certificates

To undo that, delete the copy and run the second command again.
`, cert.Leaf.NotAfter.Format("2006-01-02"), strings.ReplaceAll(fmt.Sprintf("% X", sha256.Sum256(cert.Certificate[0])), " ", ":"), filepath.Join(dir, localtls.CAFile))
	return nil
}
