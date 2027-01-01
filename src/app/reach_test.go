package app

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"personalsync/transport/tcp"
)

func linked(t *testing.T) (a, b *dev) {
	a, b = newDev(t, "a"), newDev(t, "b")
	pair(a, b)
	a.phase("done")
	b.phase("done")
	until(t, "linked", func() bool { return len(a.node.Links()) > 0 && len(b.node.Links()) > 0 })
	return a, b
}

// relink links again. The program does that over Tor, which is off here.
func relink(from, to *dev) {
	from.t.Helper()
	ok(from.t, dialTo(from, to))
}

func dialTo(from, to *dev) error {
	tr := &tcp.Transport{}
	tr.SetAddr(to.Profile.ID, to.listening.String())
	_, err := from.node.Connect(from.ctx, tr, to.Profile.ID)
	return err
}

func (d *dev) id() string { return d.Profile.ID.Onion() }

func TestNotify(t *testing.T) {
	a, b := linked(t)
	s, err := a.SendNote("", "Tea\nis \u202eready", "two\nlines\x1b[31m")
	ok(t, err)
	if len(s) != 1 || s[0] != (Sent{Device: "b"}) {
		t.Fatal(s)
	}
	if n := <-b.notes; !reflect.DeepEqual(n, Note{From: "a", Title: "Tea is ready", Text: "two\nlines[31m", Quote: true}) {
		t.Errorf("%+v", n)
	}
	ok(t, b.mute(a.id(), true))
	if !b.state().Devices[0].Muted {
		t.Error("not shown as muted")
	}
	if s, _ = a.SendNote(b.id(), "x", ""); !strings.Contains(s[0].Problem, "does not show") {
		t.Error(s)
	}
	ok(t, b.mute(a.id(), false))
	if s, _ = a.SendNote(b.id(), strings.Repeat("é", 5000), strings.Repeat("\"", 9000)); s[0].Problem != "" {
		t.Error(s)
	}
	if n := <-b.notes; len([]rune(n.Title)) != maxTitle || len([]rune(n.Text)) != maxText {
		t.Error(len(n.Title), len(n.Text))
	}
	if _, err = a.SendNote("", " \n", "x"); err == nil {
		t.Error("no title")
	}
	b.Stop()
	until(t, "gone", func() bool { return len(a.node.Links()) == 0 })
	for _, title := range []string{"first", "second"} {
		if s, _ = a.SendNote("", title, ""); s[0].Problem != "" || !s[0].Later {
			t.Error(s)
		}
	}
	select {
	case n := <-b.notes:
		t.Error(n)
	default:
	}
	// They are shown when it is back, also if this one was restarted.
	a.Stop()
	for _, d := range []*dev{a, b} {
		p, err := d.Profile.Reopen()
		ok(t, err)
		d.start(p)
	}
	relink(a, b)
	for _, title := range []string{"first", "second"} {
		if n := <-b.notes; n.Title != title || n.From != "a" {
			t.Error(n)
		}
	}
	a.editWaiting(func(l []waitingNote) []waitingNote {
		if len(l) != 0 {
			t.Error("still waiting", l)
		}
		return l
	})
}

// echo answers everything it got, only after the other side has ended.
func echo(t *testing.T) string {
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
				if b, err := io.ReadAll(c); err == nil {
					c.Write(b)
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func free(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	defer ln.Close()
	return ln.Addr().String()
}

func through(addr string, b []byte) ([]byte, error) {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	go func() {
		c.Write(b)
		c.(*net.TCPConn).CloseWrite()
	}()
	return io.ReadAll(c)
}

func TestTunnel(t *testing.T) {
	a, b := linked(t)
	target, here := echo(t), free(t)
	ok(t, a.addTunnel(here, b.id(), target))
	if err := a.addTunnel(here, b.id(), target); err == nil {
		t.Error("two at one address")
	}
	if got, err := through(here, []byte("x")); err == nil {
		t.Errorf("not allowed yet, got %q", got)
	}
	until(t, "says why", func() bool { return strings.Contains(a.state().Tunnels[0].Problem, "not allowed") })
	// Allowed for others, or for another address, is not enough.
	ok(t, b.allow(free(t), a.id()))
	if _, err := through(here, []byte("x")); err == nil {
		t.Error("reached an address that is not allowed")
	}
	if err := b.allow(target, "x.onion"); err == nil {
		t.Error("allowed a stranger")
	}

	ok(t, b.allow(target, a.id()))
	big := make([]byte, 5<<20)
	rand.Read(big)
	errs := make(chan error, 8)
	for i := range cap(errs) {
		go func() {
			want := big[:len(big)>>i]
			got, err := through(here, want)
			if err == nil && !bytes.Equal(got, want) {
				err = errors.New("damaged")
			}
			errs <- err
		}()
	}
	for range cap(errs) {
		ok(t, <-errs)
	}
	until(t, "no problem now", func() bool { return a.state().Tunnels[0].Problem == "" })

	// One device cannot use up everything.
	var many []net.Conn
	for range 210 {
		c, err := net.Dial("tcp", here)
		ok(t, err)
		many = append(many, c)
	}
	until(t, "too many", func() bool {
		// The state is about the last attempt, and those above end in any order.
		c, err := net.Dial("tcp", here)
		ok(t, err)
		many = append(many, c)
		time.Sleep(50 * time.Millisecond)
		return strings.Contains(a.state().Tunnels[0].Problem, "too many")
	})
	for _, c := range many {
		c.Close()
	}
	until(t, "free again", func() bool { got, err := through(here, []byte("hi")); return err == nil && string(got) == "hi" })

	// Taking it back ends what is open, with an error.
	ends := func(what string, f func()) {
		t.Helper()
		c, err := net.Dial("tcp", here)
		ok(t, err)
		defer c.Close()
		c.Write([]byte("x"))
		time.Sleep(200 * time.Millisecond)
		f()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		var late net.Error
		if n, err := c.Read(make([]byte, 1)); n != 0 || err == nil || err == io.EOF || errors.As(err, &late) && late.Timeout() {
			t.Error(what, n, err)
		}
	}
	ends("denied", func() { ok(t, b.deny(target, a.id())) })
	if _, err := through(here, nil); err == nil {
		t.Error("still allowed")
	}
	ok(t, b.allow(target, all))
	if err := b.deny(target, a.id()); err == nil {
		t.Error("denied one of all")
	}
	ends("link lost", func() {
		for _, l := range a.node.Links() {
			l.Close()
		}
	})
	until(t, "no links", func() bool { return len(a.node.Links())+len(b.node.Links()) == 0 })
	relink(a, b)
	until(t, "works on the next link", func() bool { got, err := through(here, []byte("hi")); return err == nil && string(got) == "hi" })
	ends("tunnel removed", func() { ok(t, a.removeTunnel(here)) })
	if _, err := net.Dial("tcp", here); err == nil {
		t.Error("still listening")
	}
}

func TestRulesStay(t *testing.T) {
	a, b := linked(t)
	target, here := echo(t), free(t)
	ok(t, b.allow(target, a.id()))
	ok(t, a.addTunnel(here, b.id(), target))
	ok(t, a.mute(b.id(), true))
	p := a.Profile
	ok(t, a.Stop())
	a.start(p)
	until(t, "old link gone", func() bool { return len(b.node.Links()) == 0 })
	relink(a, b)
	until(t, "tunnel after a restart", func() bool { got, err := through(here, []byte("hi")); return err == nil && string(got) == "hi" })
	if s := a.state(); !s.Devices[0].Muted || len(s.Tunnels) != 1 {
		t.Error(s)
	}
	// They are this device's own.
	filepath.WalkDir(a.state().Folder, func(p string, _ os.DirEntry, _ error) error {
		if filepath.Base(p) == rulesFile {
			t.Error("synced", p)
		}
		return nil
	})
	// A device that was removed gets nothing back by being paired again.
	ok(t, b.group.Remove(a.Profile.ID))
	until(t, "rules forgotten", func() bool { return len(b.state().Allowed) == 0 })
	ok(t, a.group.Remove(b.Profile.ID))
	until(t, "tunnel gone", func() bool { s := a.state(); return len(s.Tunnels) == 0 })
	if _, err := net.Dial("tcp", here); err == nil {
		t.Error("still listening")
	}
}
