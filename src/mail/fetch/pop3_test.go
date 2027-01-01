package fetch

import (
	"bufio"
	"context"
	"io"
	"net"
	"testing"
	"time"

	"personalsync/mail/account"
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
