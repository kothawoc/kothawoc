package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"selfgroup/disk"
	"selfgroup/mail/fetch"
	"selfgroup/profile"
)

func mailCommand(p *profile.Profile, args []string) error {
	d, err := syncedFolder(p.Dir)
	if err != nil {
		return err
	}
	defer d.Close()
	cmd := "list"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	list, loadErr := fetch.Load(d)
	switch {
	case cmd == "list" && len(args) == 0:
		for _, a := range list {
			fmt.Printf("%s\t%s\t%s %s (%s)\n", a.Name, a.User, a.Protocol, a.Server, a.Security)
			for _, f := range a.Folders {
				fmt.Printf("\t%s -> %s\n", f.Remote, f.Local)
			}
		}
		return loadErr
	case cmd == "add":
		return addAccount(d, args)
	case cmd == "check" && len(args) == 1:
		i := slices.IndexFunc(list, func(a fetch.Account) bool { return a.Name == args[0] })
		if i < 0 {
			return errors.Join(fmt.Errorf("no usable account %q", args[0]), loadErr)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		folders, err := fetch.Check(ctx, list[i])
		if err != nil {
			return err
		}
		fmt.Println("Logged in. Folders:")
		for _, f := range folders {
			fmt.Println("  " + f)
		}
		return nil
	case cmd == "remove" && len(args) == 1:
		return fetch.Remove(d, args[0])
	}
	return errors.New("usage: mail [add ... | check NAME | remove NAME]")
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

func addAccount(d disk.FS, args []string) error {
	fs := flag.NewFlagSet("mail add", flag.ExitOnError)
	pop := fs.Bool("pop3", false, "use POP3 instead of IMAP")
	starttls := fs.Bool("starttls", false, "switch to TLS after connecting")
	plain := fs.Bool("plain", false, "no encryption, only for 127.0.0.1")
	var folders []fetch.Folder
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
		folders = append(folders, fetch.Folder{Remote: remote, Local: local})
		return nil
	})
	fs.Parse(args)
	if fs.NArg() != 3 {
		return errors.New("usage: mail add [options] NAME USER HOST[:PORT]")
	}
	a := fetch.Account{Name: fs.Arg(0), User: fs.Arg(1), Server: fs.Arg(2), Protocol: "imap", Security: "tls", Folders: folders}
	port := "993"
	if *starttls || *plain {
		port = "143"
	}
	switch {
	case *starttls && *plain:
		return errors.New("choose -starttls or -plain")
	case *starttls:
		a.Security = "starttls"
	case *plain:
		a.Security = "none"
	}
	if *pop {
		if a.Protocol, port = "pop3", "995"; *plain {
			port = "110"
		}
		if len(folders) > 0 {
			return errors.New("POP3 has no folders")
		}
	} else if len(folders) == 0 {
		a.Folders = []fetch.Folder{{Remote: "INBOX", Local: "Inbox"}}
	}
	if _, _, err := net.SplitHostPort(a.Server); err != nil {
		a.Server = net.JoinHostPort(strings.Trim(a.Server, "[]"), port)
	}
	password, err := askPassword()
	if err != nil {
		return err
	}
	if err := fetch.Save(d, a, password); err != nil {
		return err
	}
	fmt.Printf("Added. Mail is fetched while run is going. To try the account first: mail check %s\n", a.Name)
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
