package fetch

import (
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/emersion/go-imap/v2"

	"personalsync/mail"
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
