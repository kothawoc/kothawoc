package fetch

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"personalsync/mail/account"
	"personalsync/mail/mailtest"
)

// oddPOP3 is a server whose answers a test decides. An empty answer closes the
// connection, and "wait" never comes.
func oddPOP3(t *testing.T, answer func(cmd string) string) account.Account {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				io.WriteString(c, "+OK hello\r\n")
				for in := bufio.NewScanner(c); in.Scan(); {
					switch s := answer(in.Text()); s {
					case "":
						return
					case "wait":
					default:
						io.WriteString(c, s+"\r\n")
					}
				}
			}()
		}
	}()
	return account.Account{Name: "pop", Protocol: "pop3", Server: ln.Addr().String(), Security: "none", User: "ann", Password: "secret"}
}

// answerPOP3 has the usual answers for messages, each with an ID. TOP is not known.
func answerPOP3(cmd string, ids []string, msgs []string) string {
	var n int
	name, arg, _ := strings.Cut(cmd, " ")
	fmt.Sscan(arg, &n)
	s := "+OK"
	switch name {
	case "STAT":
		return fmt.Sprintf("+OK %d 1000", len(msgs))
	case "UIDL":
		for i, id := range ids {
			s += fmt.Sprintf("\r\n%d %s", i+1, id)
		}
		return s + "\r\n."
	case "LIST":
		for i, m := range msgs {
			s += fmt.Sprintf("\r\n%d %d", i+1, len(m))
		}
		return s + "\r\n."
	case "TOP":
		return "-ERR unknown command"
	case "RETR":
		return "+OK\r\n" + strings.ReplaceAll(msgs[n-1], "\r\n.", "\r\n..") + "."
	}
	return s
}

func TestPOP3OneBroken(t *testing.T) {
	msgs := []string{mailtest.Text("one"), mailtest.Text("two"), mailtest.Text("three")}
	var mu sync.Mutex
	broken := true
	acc := oddPOP3(t, func(cmd string) string {
		mu.Lock()
		defer mu.Unlock()
		if broken && cmd == "RETR 2" {
			return "-ERR cannot open message"
		}
		return answerPOP3(cmd, []string{"a", "b", "c"}, msgs)
	})
	d, f := newDevice(t, 1, nil)
	ok(t, f.once(t, acc))
	if n := d.Count("state"); n != 2 {
		t.Fatal(n, "messages, one broken one keeps the others away")
	}
	mu.Lock()
	broken = false
	mu.Unlock()
	ok(t, f.once(t, acc))
	if n := d.Count("state"); n != 3 {
		t.Fatal(n, "messages when it can be read again")
	}
}

func TestPOP3SameID(t *testing.T) {
	msgs := []string{mailtest.Text("one"), mailtest.Text("two")}
	acc := oddPOP3(t, func(cmd string) string { return answerPOP3(cmd, []string{"a", "a"}, msgs) })
	d, f := newDevice(t, 1, nil)
	ok(t, f.once(t, acc))
	if n := d.Count("state"); n != 2 {
		t.Fatal(n, "messages")
	}
}

// A lost link must not make everything before it be fetched again.
func TestPOP3Lost(t *testing.T) {
	msgs := []string{mailtest.Text("one"), mailtest.Text("two")}
	var mu sync.Mutex
	down, first := true, 0
	acc := oddPOP3(t, func(cmd string) string {
		mu.Lock()
		defer mu.Unlock()
		if cmd == "RETR 1" {
			first++
		}
		if down && cmd == "RETR 2" {
			return ""
		}
		return answerPOP3(cmd, []string{"a", "b"}, msgs)
	})
	d, f := newDevice(t, 1, nil)
	if err := f.once(t, acc); err == nil {
		t.Fatal("no error")
	}
	mu.Lock()
	down = false
	mu.Unlock()
	ok(t, f.once(t, acc))
	if n := d.Count("state"); n != 2 || first != 1 {
		t.Fatal(n, "messages, the first fetched", first, "times")
	}
}

func TestPOP3Check(t *testing.T) {
	var mu sync.Mutex
	instead := map[string]string{}
	set := func(cmd, s string) { mu.Lock(); defer mu.Unlock(); instead[cmd] = s }
	acc := oddPOP3(t, func(cmd string) string {
		mu.Lock()
		defer mu.Unlock()
		if s, ok := instead[cmd]; ok {
			return s
		}
		return answerPOP3(cmd, nil, nil)
	})
	check := func() error { _, err := Check(t.Context(), acc, nil); return err }
	set("QUIT", "")
	if err := check(); err != nil {
		t.Error("no answer to QUIT:", err)
	}
	set("UIDL", "-ERR unknown command")
	if err := check(); !errors.Is(err, errUIDL) {
		t.Error("without UIDL nothing could be fetched later:", err)
	}
	for s, login := range map[string]bool{"[IN-USE] locked": false, "[SYS/TEMP] try later": false, "[login-delay] too soon": false, "[AUTH] wrong": true} {
		set("PASS secret", "-ERR "+s)
		if err := check(); errors.Is(err, errLogin) != login || !strings.Contains(err.Error(), s) {
			t.Error(s, err)
		}
	}
}

func TestPOP3Stops(t *testing.T) {
	acc := oddPOP3(t, func(string) string { return "wait" })
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	began := time.Now()
	done := make(chan error, 1)
	go func() { _, err := Check(ctx, acc, nil); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("no error")
		}
	case <-time.After(5 * time.Second):
		t.Error("still waits after", time.Since(began))
	}
}
