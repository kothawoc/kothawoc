package fetch

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"personalsync/mail"
	"personalsync/mail/account"
)

// A link that always breaks after some time still gets everything here in the end,
// and never half a message.
func TestBrokenLink(t *testing.T) {
	p := newProvider(t, false, imap.CapSet{imap.CapIMAP4rev1: {}})
	const count = 40
	want := map[string]bool{}
	for i := range count {
		s := fmt.Sprintf("Subject: number %d\r\n\r\n%s", i, strings.Repeat(fmt.Sprintf("line %d\r\n", i), 500+50*i))
		want[s] = true
		if _, err := p.user.Append("INBOX", strings.NewReader(s), &imap.AppendOptions{Time: arrived}); err != nil {
			t.Fatal(err)
		}
	}
	d, f := newDevice(t, 1, p.client)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	defer ln.Close()
	var allowed atomic.Int64
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", p.addr)
			if err != nil {
				c.Close()
				return
			}
			go io.Copy(far, c)
			go func() {
				io.CopyN(c, far, allowed.Load())
				c.Close()
				far.Close()
			}()
		}
	}()
	a := p.account()
	a.Server = ln.Addr().String()
	a.Folders = a.Folders[:1]
	stored := func() int { return len(d.Files.List(mail.Root + "/state")) }
	tries, last := 0, 0
	for ; ; tries++ {
		allowed.Store(int64(60_000 + tries*1_234)) // it breaks at other places
		err := f.once(t, a)
		if err == nil {
			break
		}
		if tries == 100 {
			t.Fatal("no end in sight:", stored(), err)
		}
		last = max(last, stored())
	}
	if tries < 5 || last == 0 || stored() != count {
		t.Errorf("broke %d times, %d messages", tries, stored())
	}
	for _, r := range d.Files.List(mail.Root + "/messages") {
		b, _, err := d.Files.Read(r.Path)
		if err != nil || !want[string(b)] {
			t.Error("damaged:", r.Path, len(b), err)
		}
		delete(want, string(b))
	}
	if len(want) > 0 {
		t.Error(len(want), "are missing")
	}
}

// A server that says nothing after hello must not hold up what is stopped.
func TestIMAPStops(t *testing.T) {
	for _, hello := range []string{"", "* OK [CAPABILITY IMAP4rev1] hello\r\n"} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		ok(t, err)
		defer ln.Close()
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				io.WriteString(c, hello)
			}
		}()
		acc := account.Account{Name: "x", Protocol: "imap", Server: ln.Addr().String(), Security: "none", User: "ann", Password: "secret"}
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { _, err := Check(ctx, acc, nil); done <- err }()
		select {
		case err := <-done:
			if err == nil {
				t.Error("no error")
			}
		case <-time.After(5 * time.Second):
			t.Errorf("still waits after %q", hello)
		}
	}
}

// Some servers close the connection without an answer to LOGOUT.
func TestIMAPCheckWithoutGoodbye(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		io.WriteString(c, "* OK [CAPABILITY IMAP4rev1] hello\r\n")
		for in := bufio.NewScanner(c); in.Scan(); {
			f := strings.Fields(in.Text())
			if f[1] == "LOGOUT" {
				return
			}
			io.WriteString(c, f[0]+" OK done\r\n")
		}
	}()
	acc := account.Account{Name: "x", Protocol: "imap", Server: ln.Addr().String(), Security: "none", User: "ann", Password: "secret"}
	_, err = Check(t.Context(), acc, nil)
	ok(t, err)
}

func TestIMAPOneBroken(t *testing.T) {
	for _, silent := range []bool{false, true} {
		p := newProvider(t, false, nil)
		p.silent.Store(silent)
		for _, s := range []string{"one", "two", "three"} {
			p.add("INBOX", s)
		}
		p.broken.Store(2)
		d, f := newDevice(t, 1, p.client)
		ok(t, f.once(t, p.account()))
		if n := d.Count("state"); n != 2 {
			t.Fatal(n, "messages, one broken one keeps the others away")
		}
		p.add("INBOX", "four")
		p.broken.Store(0)
		ok(t, f.once(t, p.account()))
		if n := d.Count("state"); n != 4 {
			t.Fatal(n, "messages when it can be read again")
		}
	}
}
