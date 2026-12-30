package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"selfgroup/disk"
	"selfgroup/identity"
	"selfgroup/mail/account"
	"selfgroup/mail/fetch"
	"selfgroup/mail/send"
	"selfgroup/mail/sign"
	"selfgroup/profile"
)

func mailCommand(p *profile.Profile, args []string) error {
	cmd := "list"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if cmd == "verify" && len(args) <= 1 {
		return verify(p, args)
	}
	d, err := syncedFolder(p.Dir)
	if err != nil {
		return err
	}
	defer d.Close()
	list, loadErr := account.Load(d)
	find := func(name string) (account.Account, error) {
		i := slices.IndexFunc(list, func(a account.Account) bool { return a.Name == name })
		if i < 0 {
			return account.Account{}, errors.Join(fmt.Errorf("no usable account %q", name), loadErr)
		}
		return list[i], nil
	}
	switch {
	case cmd == "list" && len(args) == 0:
		for _, a := range list {
			fmt.Printf("%s\t%s\n", a.Name, a.User)
			if a.Protocol != "" {
				fmt.Printf("\tfetch from %s, %s (%s)\n", a.Server, a.Protocol, a.Security)
			}
			for _, f := range a.Folders {
				fmt.Printf("\t\t%s -> %s\n", f.Remote, f.Local)
			}
			if a.Send.Server != "" {
				fmt.Printf("\tsend through %s (%s) for %s, from %s\n", a.Send.Server, a.Send.Security, strings.Join(a.Addresses, ", "), deviceName(p, a.Send.Device))
			}
		}
		return loadErr
	case cmd == "add":
		return addAccount(d, list, args)
	case cmd == "check" && len(args) == 1:
		a, err := find(args[0])
		if err != nil {
			return err
		}
		return checkAccount(a)
	case cmd == "remove" && len(args) == 1:
		return account.Remove(d, args[0])
	case cmd == "via" && len(args) >= 1:
		id, err := deviceNamed(p, args[0])
		if err != nil {
			return err
		}
		return sendVia(d, list, id, args[1:], find)
	case cmd == "outbox" && len(args) == 0:
		entries, err := send.Load(d)
		for _, e := range entries {
			plan := e.Plan(list)
			state := "to be sent with " + plan.Account.Name
			switch {
			case e.Answer.Drop:
				state = "to be dropped"
			case plan.Ask != "":
				state = "HELD: " + plan.Ask
				if len(plan.Likely) > 0 {
					state += " (perhaps use " + strings.Join(plan.Likely, " or ") + ")"
				}
			case e.Status.Reason != "":
				state += ", will try again: " + e.Status.Reason
			}
			if plan.Ask == "" && plan.Device != (identity.ID{}) {
				state += ", by " + deviceName(p, plan.Device)
			}
			fmt.Printf("%s\t%s\n\tfrom %s to %s, %s\n\t%s\n", e.ID, e.Subject, e.From, strings.Join(e.Status.To, ", "),
				e.Created.Local().Format("2006-01-02 15:04"), state)
		}
		return err
	case cmd == "send" || cmd == "drop" && len(args) == 1:
		fs := flag.NewFlagSet("mail send", flag.ExitOnError)
		always := fs.Bool("always", false, "use the account for this address from now on")
		fs.Parse(args)
		args = fs.Args()
		if cmd == "send" && len(args) != 2 {
			return errors.New("usage: mail send [-always] ID NAME")
		}
		entries, err := send.Load(d)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(entries, func(e send.Entry) bool { return e.ID == args[0] })
		if i < 0 {
			return fmt.Errorf("no message %q in the outbox", args[0])
		}
		if cmd == "drop" {
			return send.Drop(d, entries[i])
		}
		a, err := find(args[1])
		if err != nil {
			return err
		}
		if a.Send.Server == "" {
			return fmt.Errorf("account %s is only for fetching", a.Name)
		}
		if *always {
			if got, ok, _ := account.Choose(list, entries[i].From); !ok || got.Name != a.Name {
				a.Addresses = append(a.Addresses, entries[i].From)
				if err := account.Save(d, a, a.Password); err != nil {
					return err
				}
			}
		}
		return send.Choose(d, entries[i], a)
	}
	return errors.New("usage: mail [add | check | remove | via | outbox | send | drop | verify], see selfgroup -h")
}

func checkAccount(a account.Account) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var failed error
	if a.Protocol != "" {
		if folders, err := fetch.Check(ctx, a); err != nil {
			failed = fmt.Errorf("fetching: %w", err)
		} else {
			fmt.Println("Fetching: logged in. Folders:")
			for _, f := range folders {
				fmt.Println("  " + f)
			}
		}
	}
	if a.Send.Server != "" {
		if err := send.Check(ctx, a); err != nil {
			failed = errors.Join(failed, fmt.Errorf("sending: %w", err))
		} else {
			fmt.Println("Sending: logged in.")
		}
	}
	return failed
}

// deviceName is how a device is shown.
func deviceName(p *profile.Profile, id identity.ID) string {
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

func deviceNamed(p *profile.Profile, name string) (identity.ID, error) {
	switch name {
	case "this":
		return p.ID, nil
	case "any":
		return identity.ID{}, nil
	}
	peers, err := p.Peers()
	if err != nil {
		return identity.ID{}, err
	}
	var found []identity.ID
	for _, q := range peers {
		if q.Name == name {
			found = append(found, q.ID)
		}
	}
	if len(found) != 1 {
		return identity.ID{}, fmt.Errorf("%d trusted devices are named %q; use \"this\", \"any\" or a name that peers shows", len(found), name)
	}
	return found[0], nil
}

// sendVia sets which device sends, for the named accounts or all.
func sendVia(d disk.FS, list []account.Account, id identity.ID, names []string, find func(string) (account.Account, error)) error {
	if len(names) > 0 {
		list = nil
		for _, n := range names {
			a, err := find(n)
			if err != nil {
				return err
			}
			if a.Send.Server == "" {
				return fmt.Errorf("account %s is only for fetching", n)
			}
			list = append(list, a)
		}
	}
	n := 0
	for _, a := range list {
		if a.Send.Server == "" {
			continue
		}
		a.Send.Device = id
		if err := account.Save(d, a, a.Password); err != nil {
			return err
		}
		n++
	}
	if n == 0 {
		return errors.New("no account to send with")
	}
	return nil
}

func verify(p *profile.Profile, args []string) error {
	in := os.Stdin
	if len(args) == 1 {
		f, err := os.Open(args[0])
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	}
	b, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	by, at, err := sign.Check(b)
	if err != nil {
		return err
	}
	fmt.Printf("Unchanged since it was signed on %s by %s\n%s\n%s\n", at.Local().Format("2006-01-02 15:04"), deviceName(p, by), by, by.Onion())
	return nil
}

// syncedFolder opens "self". A running program sees what is changed in it.
func syncedFolder(dir string) (disk.FS, error) {
	self := filepath.Join(dir, "self")
	d, err := disk.Plain(self)
	if err == nil {
		if _, err = d.Lstat(".sync"); err == nil {
			return d, nil
		}
		d.Close()
	}
	if _, err := os.Stat(filepath.Join(dir, "sync", "index")); err == nil {
		return nil, fmt.Errorf("the synced folder %s is missing", self)
	}
	if err := os.MkdirAll(filepath.Join(self, ".sync"), 0o700); err != nil {
		return nil, err
	}
	return disk.Plain(self)
}

func addAccount(d disk.FS, list []account.Account, args []string) error {
	fs := flag.NewFlagSet("mail add", flag.ExitOnError)
	pop := fs.Bool("pop3", false, "use POP3 instead of IMAP")
	starttls := fs.Bool("starttls", false, "switch to TLS after connecting")
	plain := fs.Bool("plain", false, "no encryption, only for 127.0.0.1")
	smtp := fs.String("smtp", "", "server to send through")
	unsigned := fs.Bool("unsigned", false, "do not sign with the device key")
	var folders []account.Folder
	fs.Func("folder", "REMOTE[=LOCAL]", func(s string) error {
		remote, local, ok := strings.Cut(s, "=")
		if strings.EqualFold(remote, "inbox") {
			remote = "INBOX"
		}
		if !ok {
			local = remote
			if remote == "INBOX" {
				local = "Inbox"
			}
		}
		folders = append(folders, account.Folder{Remote: remote, Local: local})
		return nil
	})
	var addresses []string
	fs.Func("address", "ADDRESS", func(s string) error { addresses = append(addresses, s); return nil })
	fs.Parse(args)
	if *starttls && *plain {
		return errors.New("choose -starttls or -plain")
	}
	if n := fs.NArg(); n != 3 && !(n == 2 && *smtp != "") {
		return errors.New("usage: mail add [options] NAME USER [HOST[:PORT]]")
	}
	// server fills in the port, and the security that is usual for it.
	server := func(s, tls, open string) (string, string) {
		security := "tls"
		if *starttls {
			security = "starttls"
		} else if *plain {
			security = "none"
		}
		_, port, err := net.SplitHostPort(s)
		if err != nil {
			port = tls
			if security != "tls" {
				port = open
			}
			s = net.JoinHostPort(strings.Trim(s, "[]"), port)
		}
		if security == "tls" && (port == "143" || port == "587") {
			security = "starttls"
		}
		return s, security
	}
	a := account.Account{Name: fs.Arg(0), User: fs.Arg(1), Folders: folders}
	if fs.NArg() == 3 {
		a.Protocol = "imap"
		if *pop {
			a.Protocol = "pop3"
			a.Server, a.Security = server(fs.Arg(2), "995", "110")
			if len(folders) > 0 {
				return errors.New("POP3 has no folders")
			}
		} else {
			a.Server, a.Security = server(fs.Arg(2), "993", "143")
			if len(folders) == 0 {
				a.Folders = []account.Folder{{Remote: "INBOX", Local: "Inbox"}}
			}
		}
	} else if *pop || len(folders) > 0 {
		return errors.New("-pop3 and -folder need a server to fetch from")
	}
	if *smtp != "" {
		a.Send.Server, a.Send.Security = server(*smtp, "465", "587")
		a.Send.Unsigned = *unsigned
		if len(addresses) == 0 {
			if !strings.Contains(a.User, "@") {
				return errors.New("which address is it for? Add -address")
			}
			addresses = []string{a.User}
		}
		a.Addresses = addresses
	} else if *unsigned || len(addresses) > 0 {
		return errors.New("-address and -unsigned are for sending, which needs -smtp")
	}
	for _, old := range list {
		if old.Name == a.Name {
			a.Send.Device = old.Send.Device // set with "mail via"
			if a.Send.Server == "" {
				a.Send = account.Send{}
			}
		}
	}
	password, err := askPassword()
	if err != nil {
		return err
	}
	if err := account.Save(d, a, password); err != nil {
		return err
	}
	fmt.Printf("Added. It is used while run is going. To try whether it works: mail check %s\n", a.Name)
	return nil
}

func askPassword() (string, error) {
	if in := int(os.Stdin.Fd()); term.IsTerminal(in) {
		fmt.Fprint(os.Stderr, "Password for this account: ")
		b, err := term.ReadPassword(in)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	s, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if s = strings.TrimRight(s, "\r\n"); s == "" {
		return "", errors.Join(errors.New("no password given"), err)
	}
	return s, nil
}
