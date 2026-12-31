package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"personalsync/app"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/mail/account"
	"personalsync/mail/fetch"
	"personalsync/mail/send"
	"personalsync/mail/sign"
	"personalsync/profile"
)

func mailCommand(p *profile.Profile, args []string) error {
	cmd := "list"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if cmd == "verify" && len(args) <= 1 {
		return verify(p, args)
	}
	d, err := syncedFolder(p)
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
			if a.Back != 0 {
				fmt.Println("\treading, moving and deleting is sent back")
			}
			for _, f := range a.Folders {
				fmt.Printf("\t\t%s -> %s\n", f.Remote, f.Local)
			}
			if a.Send.Server != "" {
				fmt.Printf("\tsend through %s (%s) for %s, from %s\n", a.Send.Server, a.Send.Security, strings.Join(a.Addresses, ", "), app.DeviceName(p, a.Send.Device))
			}
			if a.Holder != (identity.ID{}) {
				fmt.Printf("\tonly %s has the password, and fetches and sends\n", app.DeviceName(p, a.Holder))
			}
		}
		return loadErr
	case cmd == "add":
		return addAccount(p, d, list, args)
	case cmd == "check" && len(args) == 1:
		a, err := find(args[0])
		if err != nil {
			return err
		}
		if a, err = a.Unlock(p.ID, p.MailPassword); err != nil {
			return err
		}
		return checkAccount(p, a)
	case cmd == "remove" && len(args) == 1:
		return errors.Join(account.Remove(d, args[0]), p.SetMailPassword(args[0], ""))
	case cmd == "back" && len(args) == 2 && (args[0] == "on" || args[0] == "off"):
		return app.SendBack(d, args[1], args[0] == "on")
	case cmd == "only" && len(args) == 2 && (args[0] == "here" || args[0] == "everywhere"):
		return app.OnlyHere(p, d, args[1], args[0] == "here")
	case cmd == "via" && len(args) >= 1:
		id, err := deviceNamed(p, args[0])
		if err != nil {
			return err
		}
		return sendVia(d, list, id, args[1:], find)
	case cmd == "sent" && len(args) == 0:
		var l []app.SentMail
		if err := app.Ask(p, app.Request{Do: "sent"}, &l); err != nil {
			return err
		}
		for _, m := range l {
			fmt.Printf("%s\t%s\n", m.Time.Local().Format("2006-01-02 15:04"), m.Subject)
			for _, w := range m.Ways {
				how := "through the provider"
				if w.Direct {
					how = "directly"
				}
				fmt.Printf("\t%s\t%s\n", w.To, how)
			}
		}
		return nil
	case cmd == "outbox" && len(args) == 0:
		entries, err := send.Load(d)
		for _, e := range entries {
			plan := e.Plan(list, nil)
			state := "to be sent with " + plan.Account.Name
			switch {
			case e.Answer.Drop:
				state = "to be dropped"
			case plan.Ask != "":
				state = "HELD: " + plan.Ask
				if len(plan.Likely) > 0 {
					state += " (perhaps use " + strings.Join(plan.Likely, " or ") + ")"
				}
			case len(plan.Provider) == 0:
				state = "goes directly to " + strings.Join(plan.Waits, ", ")
			case e.Status.Reason != "":
				state += ", will try again: " + e.Status.Reason
			}
			if plan.Ask == "" && plan.Device != (identity.ID{}) {
				state += ", by " + app.DeviceName(p, plan.Device)
			}
			fmt.Printf("%s\t%s\n\tfrom %s to %s, %s\n\t%s\n", e.ID, e.Subject, e.From, strings.Join(e.Status.To, ", "),
				e.Created.Local().Format("2006-01-02 15:04"), state)
		}
		return err
	case cmd == "take" && len(args) == 1:
		return errors.Join(app.TakeHeld(d, list, args[0], p.ID), loadErr)
	case cmd == "send" || cmd == "drop" && len(args) == 1:
		fs := flag.NewFlagSet("mail send", flag.ExitOnError)
		always := fs.Bool("always", false, "use the account for this address from now on")
		fs.Parse(args)
		args = fs.Args()
		if cmd == "send" && len(args) != 2 {
			return errors.New("usage: mail send [-always] ID NAME")
		}
		if cmd == "drop" {
			return app.DropHeld(d, args[0])
		}
		return errors.Join(app.SendHeld(d, list, args[0], args[1], *always), loadErr)
	}
	return errors.New("usage: mail [add | check | remove | via | only | back | outbox | send | take | drop | verify], see personalsync -h")
}

// checkAccount logs in. For one that is only used through Tor, the running program
// does it, as that has the connection.
func checkAccount(p *profile.Profile, a account.Account) error {
	if a.Tor {
		var c app.AccountCheck
		if err := app.Ask(p, app.Request{Do: "account.check", Name: a.Name}, &c); err != nil {
			return err
		}
		var failed error
		if c.Fetching != "" {
			failed = errors.New("fetching: " + c.Fetching)
		} else if a.Protocol != "" {
			fmt.Println("Fetching: logged in through Tor. Folders:")
			for _, f := range c.Folders {
				fmt.Println("  " + f)
			}
		}
		if c.Sending != "" {
			failed = errors.Join(failed, errors.New("sending: "+c.Sending))
		} else if a.Send.Server != "" {
			fmt.Println("Sending: logged in through Tor.")
		}
		return failed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var failed error
	if a.Protocol != "" {
		if folders, err := fetch.Check(ctx, a, nil); err != nil {
			failed = fmt.Errorf("fetching: %w", err)
		} else {
			fmt.Println("Fetching: logged in. Folders:")
			for _, f := range folders {
				fmt.Println("  " + f)
			}
		}
	}
	if a.Send.Server != "" {
		if err := send.Check(ctx, a, nil); err != nil {
			failed = errors.Join(failed, fmt.Errorf("sending: %w", err))
		} else {
			fmt.Println("Sending: logged in.")
		}
	}
	return failed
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
			if a.Holder != (identity.ID{}) {
				return fmt.Errorf("only one device has the password of %s, so it sends", n)
			}
			list = append(list, a)
		}
	}
	n := 0
	for _, a := range list {
		if a.Send.Server == "" || a.Holder != (identity.ID{}) {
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
	fmt.Printf("Unchanged since it was signed on %s by %s\n%s\n%s\n", at.Local().Format("2006-01-02 15:04"), app.DeviceName(p, by), by, by.Onion())
	return nil
}

// syncedFolder opens the synced folder. A running program sees what is changed
// in it.
func syncedFolder(p *profile.Profile) (disk.FS, error) {
	st := p.Storage()
	self := filepath.Join(p.Dir, st.Folder)
	d, err := st.Disk(self)
	if err == nil {
		if _, err = d.Lstat(".sync"); err == nil {
			return d, nil
		}
		d.Close()
	}
	if _, err := os.Stat(filepath.Join(p.Dir, st.Index, "index")); err == nil {
		return nil, fmt.Errorf("the synced folder %s is missing", self)
	}
	if err := os.MkdirAll(self, 0o700); err != nil {
		return nil, err
	}
	if d, err = st.Disk(self); err != nil {
		return nil, err
	}
	return d, d.MkdirAll(".sync")
}

func addAccount(p *profile.Profile, d disk.FS, list []account.Account, args []string) error {
	fs := flag.NewFlagSet("mail add", flag.ExitOnError)
	pop := fs.Bool("pop3", false, "use POP3 instead of IMAP")
	starttls := fs.Bool("starttls", false, "switch to TLS after connecting")
	plain := fs.Bool("plain", false, "no encryption, only for 127.0.0.1")
	smtp := fs.String("smtp", "", "server to send through")
	unsigned := fs.Bool("unsigned", false, "do not sign with the device key")
	days := fs.Int("days", 0, "fetch only mail of the last days")
	useTor := fs.Bool("tor", false, "connect only through Tor")
	only := fs.Bool("only-here", false, "keep the password on this device")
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
	security := ""
	if *starttls {
		security = "starttls"
	} else if *plain {
		security = "none"
	}
	a := account.Account{Name: fs.Arg(0), User: fs.Arg(1), Folders: folders, Days: *days, Tor: *useTor}
	if fs.NArg() == 3 {
		a.Protocol = "imap"
		if *pop {
			a.Protocol = "pop3"
			a.Server, a.Security = account.Endpoint(fs.Arg(2), security, "995", "110")
			if len(folders) > 0 {
				return errors.New("POP3 has no folders")
			}
		} else {
			a.Server, a.Security = account.Endpoint(fs.Arg(2), security, "993", "143")
			if len(folders) == 0 {
				a.Folders = []account.Folder{{Remote: "INBOX", Local: "Inbox"}}
			}
		}
	} else if *pop || len(folders) > 0 {
		return errors.New("-pop3 and -folder need a server to fetch from")
	}
	if *smtp != "" {
		a.Send.Server, a.Send.Security = account.Endpoint(*smtp, security, "465", "587")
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
	if err := app.SaveAccount(p, d, a, password, *only); err != nil {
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
