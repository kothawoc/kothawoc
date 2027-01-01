package moxserver

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"personalsync/mail/mailtest"
)

// A program that waits hears of new mail at once, also just after it has moved
// something.
func TestWaiting(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	s, err := Open(Options{Dir: t.TempDir(), Password: password})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Serve(ln)
	p := program{ln.Addr().String()}
	a := mailtest.NewDevice(t, 1, s, p)
	m := mailtest.NewMemory()
	b := mailtest.NewDevice(t, 2, m, m)
	for i := range 20 {
		if err := b.Append("Inbox", fmt.Sprint("old ", i)); err != nil {
			t.Fatal(err)
		}
	}
	mailtest.Settle(t, a, b)
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan bool)
	go func() { a.Sync.Run(ctx); close(ran) }()
	defer func() { cancel(); <-ran }()

	type heard struct {
		n  uint32
		at time.Time
	}
	news := make(chan heard, 1000)
	c, err := imapclient.DialInsecure(p.addr, &imapclient.Options{UnilateralDataHandler: &imapclient.UnilateralDataHandler{
		Mailbox: func(d *imapclient.UnilateralDataMailbox) {
			if d.NumMessages != nil {
				news <- heard{*d.NumMessages, time.Now()}
			}
		}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Login(User, password).Wait(); err != nil {
		t.Fatal(err)
	}
	p.CreateFolder("Put away")
	sel, err := c.Select("INBOX", nil).Wait()
	if err != nil {
		t.Fatal(err)
	}
	next := sel.UIDNext
	first := next - 20
	var worst time.Duration
	idle, err := c.Idle()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 30 {
		subject := fmt.Sprint("new ", i)
		if err := b.Append("Inbox", subject); err != nil {
			t.Fatal(err)
		}
		if err := b.Sync.Sync(); err != nil {
			t.Fatal(err)
		}
		came := make(chan time.Time, 1)
		wait := time.Duration(rand.IntN(60)) * time.Millisecond
		go func() { time.Sleep(wait); a.Pull(b); came <- time.Now() }()
		time.Sleep(time.Duration(rand.IntN(60)) * time.Millisecond)
		idle.Close()
		idle.Wait()
		if _, err := c.Move(imap.UIDSetNum(first), "Put away").Wait(); err != nil {
			t.Fatal(err)
		}
		first++
		if idle, err = c.Idle(); err != nil {
			t.Fatal(err)
		}
		at := <-came
		// What a program knows: an EXISTS that counts the new one. 20 stay.
		end := time.After(8 * time.Second)
		for ok := false; !ok; {
			select {
			case h := <-news:
				if h.n >= 20 && h.n <= 21 {
					ok = true
					if d := h.at.Sub(at); d > worst {
						worst = d
					}
				}
			case <-end:
				t.Errorf("round %d: not told", i)
				idle.Close()
				idle.Wait()
				st, err := c.Status("INBOX", &imap.StatusOptions{NumMessages: true}).Wait()
				t.Log(st, err, c.Mailbox())
				idle, _ = c.Idle()
				ok = true
			}
		}
		if t.Failed() {
			break
		}
		for len(news) > 0 {
			<-news
		}
	}
	t.Log("worst", worst)
	idle.Close()
}
