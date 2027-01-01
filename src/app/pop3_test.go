package app

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"personalsync/mail/account"
)

// pop3 is a mail server for one user.
type pop3 struct {
	mu   sync.Mutex
	msgs []string
	said []string // commands, without passwords
}

func (p *pop3) serve(c net.Conn) {
	defer c.Close()
	fmt.Fprint(c, "+OK hello\r\n")
	for in := bufio.NewScanner(c); in.Scan(); {
		fmt.Fprint(c, p.answer(in.Text())+"\r\n")
	}
}

func (p *pop3) answer(line string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	cmd, arg, _ := strings.Cut(line, " ")
	p.said = append(p.said, cmd)
	var n int
	fmt.Sscan(arg, &n)
	s := "+OK"
	switch cmd {
	case "USER", "NOOP", "QUIT":
	case "PASS":
		if arg != "my secret" {
			return "-ERR wrong password"
		}
	case "STAT":
		return fmt.Sprintf("+OK %d 1000", len(p.msgs))
	case "UIDL", "LIST":
		for i, m := range p.msgs {
			if s += fmt.Sprintf("\r\n%d ", i+1); cmd == "LIST" {
				s += fmt.Sprint(len(m))
			} else {
				s += fmt.Sprintf("id%d", i)
			}
		}
		return s + "\r\n."
	case "TOP", "RETR":
		m := p.msgs[n-1]
		if cmd == "TOP" {
			m, _, _ = strings.Cut(m, "\r\n\r\n")
			m += "\r\n\r\n"
		}
		return s + "\r\n" + strings.ReplaceAll(m, "\r\n.", "\r\n..") + "."
	default:
		return "-ERR unknown command"
	}
	return s
}

func (p *pop3) count(cmd string) (n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.said {
		if s == cmd {
			n++
		}
	}
	return n
}

func TestPOP3Account(t *testing.T) {
	now := time.Now().Format(time.RFC1123Z)
	p := &pop3{msgs: []string{
		"Received: by x; " + now + "\r\n" + letter("ben@example.org", "anna@example.org", "one") + ".dots\r\n..\r\n",
		"Received: by x; Wed, 4 Mar 2020 05:06:07 +0200\r\n" + letter("ben@example.org", "anna@example.org", "old"),
	}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(c)
		}
	}()
	d := newDev(t, "laptop")
	add := Request{Do: "account.add", Name: "home", Kind: "pop3", Fetch: ln.Addr().String(), User: "anna", Password: "wrong", Days: 30}
	if _, err := d.Call(add); err == nil || !strings.Contains(err.Error(), "login refused") || !strings.Contains(err.Error(), "wrong password") {
		t.Fatal("wrong password:", err)
	}
	if l := d.files.List(account.Configs); len(l) != 0 || len(d.files.List("secrets/mail")) != 0 || len(d.accounts()) != 0 {
		t.Fatal("saved with a wrong password", l)
	}
	add.Password = "my secret"
	d.call(add)
	if l := d.accounts(); len(l) != 1 || l[0].Problem != "" || l[0].IMAP {
		t.Fatal(l)
	}
	ok(t, d.SetFeature("fetch", true))
	until(t, "mail", func() bool { return len(d.mails()) > 0 })

	// Again, as after a restart.
	ok(t, d.SetFeature("fetch", false))
	p.mu.Lock()
	p.msgs = append(p.msgs, "Received: by x; "+now+"\r\n"+letter("ben@example.org", "anna@example.org", "two"))
	p.mu.Unlock()
	ok(t, d.SetFeature("fetch", true))
	until(t, "more mail", func() bool { return len(d.mails()) > 1 })
	ok(t, d.SetFeature("fetch", false))
	got := []string{}
	for _, m := range d.App.mail("Inbox", 100) {
		got = append(got, m.Subject)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"one", "two"}) {
		t.Error("in the inbox:", got)
	}
	if p.count("RETR") != 2 || p.count("DELE") != 0 {
		t.Error("fetched", p.count("RETR"), "deleted", p.count("DELE"))
	}
}

func TestAccountWithoutAnswer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // nobody accepts
	ok(t, err)
	defer ln.Close()
	d := newDev(t, "laptop")
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	x := account.Account{Name: "home", Protocol: "pop3", Server: ln.Addr().String(), Security: "none", User: "me", Password: "x"}
	x.Send = account.Send{Server: x.Server, Security: "none"}
	c := d.tryAccount(ctx, x)
	if c.Fetching != errNoAnswer.Error() || c.Sending != errNoAnswer.Error() {
		t.Errorf("%+v", c)
	}
}
