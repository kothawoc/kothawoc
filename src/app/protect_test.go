package app

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"personalsync/disk"
	"personalsync/mail/moxserver"
	"personalsync/profile"
	"personalsync/vault"
)

type memory map[string][]byte

func (m memory) Get(id string) ([]byte, error) {
	if k, ok := m[id]; ok {
		return k, nil
	}
	return nil, vault.ErrNoKey
}
func (m memory) Set(id string, k []byte) error { m[id] = k; return nil }
func (m memory) Delete(id string) error        { delete(m, id); return nil }

const private = "PRIVATE-WORD"

// readable lists the profile's files that show private content or names.
func (d *dev) readable() (list []string) {
	filepath.WalkDir(d.Profile.Dir, func(p string, e fs.DirEntry, err error) error {
		ok(d.t, err)
		b := []byte{}
		if e.Type().IsRegular() {
			b, err = os.ReadFile(p)
			ok(d.t, err)
		}
		if strings.Contains(filepath.Base(p), private) || bytes.Contains(b, []byte(private)) {
			list = append(list, p)
		}
		return nil
	})
	return list
}

// again does what whoever started the program does.
func (d *dev) again() {
	d.t.Helper()
	select {
	case <-d.Done():
	case <-time.After(10 * time.Second):
		d.t.Fatal("did not stop")
	}
	if !d.Again() {
		d.t.Fatal("ended for another reason")
	}
	a, err := d.Restart()
	ok(d.t, err)
	d.App = a
	if w := d.state().Protection.Warning; w != "" {
		d.t.Fatal(w)
	}
}

func (d *dev) read(name string) string {
	b, err := disk.ReadFile(d.folder, name)
	if err != nil {
		return err.Error()
	}
	return string(b)
}

func (d *dev) write(name, text string) {
	d.t.Helper()
	ok(d.t, disk.Put(d.folder, ".sync/tmp", name, []byte(text)))
}

// inbox returns the UID validity and the messages by UID.
func (d *dev) inbox(add string) (validity uint32, all map[imap.UID]string) {
	d.t.Helper()
	var c *imapclient.Client
	until(d.t, "mail server", func() (up bool) {
		for _, s := range d.state().Services {
			if s.Name == "imap" {
				var err error
				if c, err = imapclient.DialInsecure(s.Addr, nil); err == nil {
					up = c.Login(moxserver.User, d.pass).Wait() == nil
				}
			}
		}
		return up
	})
	defer c.Close()
	if add != "" {
		w := c.Append("INBOX", int64(len(add)), nil)
		w.Write([]byte(add))
		ok(d.t, w.Close())
		_, err := w.Wait()
		ok(d.t, err)
	}
	s, err := c.Select("INBOX", nil).Wait()
	ok(d.t, err)
	all = map[imap.UID]string{}
	if s.NumMessages > 0 {
		body := &imap.FetchItemBodySection{Peek: true}
		l, err := c.Fetch(imap.SeqSet{{Start: 1, Stop: 0}}, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{body}}).Collect()
		ok(d.t, err)
		for _, m := range l {
			all[m.UID] = string(m.FindBodySection(body))
		}
	}
	return s.UIDValidity, all
}

func TestEncryption(t *testing.T) {
	a, b := newDev(t, "a"), newDev(t, "b")
	pair(a, b)
	until(t, "paired", func() bool { return a.trusts() == "b" && b.trusts() == "a" })
	a.Stop()
	p, err := profile.OpenWith(profile.At(a.Profile.Dir), profile.Keys{Store: memory{}})
	ok(t, err)
	a.imap = "127.0.0.1:0"
	a.start(p)
	relink(a, b)

	a.write(private+".txt", "from a "+private)
	ok(t, a.folder.MkdirAll("folder "+private+"/deep"))
	a.write("folder "+private+"/deep/x", strings.Repeat(private, 20000))
	msg := "Subject: " + private + "\r\n\r\n" + private + "\r\n"
	a.call(Request{Do: "me.create", Name: "Anna"})
	a.post(a.create(Request{Name: private, Kind: "private"}), private, "")
	validity, mails := a.inbox(msg)
	if len(mails) != 1 {
		t.Fatal(mails)
	}
	until(t, "synced", func() bool { return b.read(private+".txt") == "from a "+private })
	if len(a.readable()) < 4 {
		t.Fatal("the test finds nothing:", a.readable())
	}

	if err := a.SetEncrypted(true); err == nil {
		t.Fatal("encrypted without a way to unlock it")
	}
	ok(t, a.Protect(true))
	a.again()
	if err := a.SetEncrypted(true); err == nil {
		t.Fatal("encrypted without a recovery code")
	}
	code, err := a.NewCode()
	ok(t, err)
	check := func(on bool) {
		t.Helper()
		if s := a.state(); s.Protection.Encrypted != on {
			t.Fatalf("%+v", s.Protection)
		}
		if s := a.reads(); s != "Anna: "+private {
			t.Errorf("posts: %q", s)
		}
		if l := a.readable(); (len(l) == 0) != on {
			t.Errorf("readable: %q", l)
		}
		if a.read(private+".txt") != "from a "+private || a.read("folder "+private+"/deep/x") != strings.Repeat(private, 20000) {
			t.Error("other content")
		}
		v, m := a.inbox("")
		if v != validity || len(m) != len(mails) {
			t.Errorf("mail programs start anew: %d %d, %d %d", v, validity, len(m), len(mails))
		}
		for uid, s := range mails {
			if m[uid] != s {
				t.Errorf("message %d is %q", uid, m[uid])
			}
		}
	}
	version := func() any { r, _ := a.files.Stat(private + ".txt"); return r }
	before := version()
	ok(t, a.SetEncrypted(true))
	a.again()
	check(true)
	if got := version(); !equal(got, before) {
		t.Errorf("noticed as a change: %+v, %+v", got, before)
	}

	// Everything goes on, both ways, also after another start.
	relink(a, b)
	b.write("back", "from b "+private)
	until(t, "synced to encrypted", func() bool { return a.read("back") == "from b "+private })
	a.Stop()
	p, err = profile.OpenWith(profile.At(p.Dir), profile.Keys{Code: code})
	ok(t, err)
	a.start(p)
	relink(a, b)
	a.write("there", private)
	until(t, "synced from encrypted", func() bool { return b.read("there") == private })
	check(true)
	v, m := a.inbox(strings.Replace(msg, "Subject", "X: y\r\nSubject", 1))
	if v != validity || len(m) != 2 {
		t.Error(v, len(m))
	}
	mails = m
	check(true)

	ok(t, a.SetEncrypted(false))
	a.again()
	check(false)
	if l, _ := filepath.Glob(filepath.Join(p.Dir, "*.encrypted")); len(l) != 0 {
		t.Error("left:", l)
	}
	for _, d := range []*dev{a, b} {
		if l, err := d.folder.ReadDir(".conflicts"); err == nil && len(l) > 0 {
			t.Error("conflicts", l)
		}
	}
}

func equal(a, b any) bool { return fmt.Sprintf("%+v", a) == fmt.Sprintf("%+v", b) }

// A conversion that cannot finish changes nothing, and can be tried again.
func TestEncryptionFails(t *testing.T) {
	dir := t.TempDir()
	p, err := profile.OpenWith(profile.At(dir), profile.Keys{Store: memory{}, Protect: true})
	ok(t, err)
	d := &dev{t: t, notes: make(chan Note, 1)}
	d.start(p)
	t.Cleanup(func() { d.Stop() })
	_, err = d.NewCode()
	ok(t, err)
	d.write("x", private)
	link := filepath.Join(dir, "self", "link")
	ok(t, os.Symlink("/nowhere", link))
	ok(t, d.SetEncrypted(true))
	<-d.Done()
	a, err := d.Restart()
	ok(t, err)
	d.App = a
	if s := d.state().Protection; s.Encrypted || !strings.Contains(s.Warning, "link") {
		t.Fatalf("%+v", s)
	}
	if l, _ := filepath.Glob(filepath.Join(dir, "*.encrypted")); len(l) != 0 || d.read("x") != private {
		t.Fatal(l, d.read("x"))
	}

	// As if the power had failed in the middle.
	d.Stop()
	ok(t, os.Remove(link))
	ok(t, os.WriteFile(filepath.Join(dir, "converting"), nil, 0o600))
	ok(t, os.MkdirAll(filepath.Join(dir, "self.encrypted", "half"), 0o700))
	d.start(d.Profile)
	if d.read("x") != private {
		t.Fatal(d.read("x"))
	}
	ok(t, d.SetEncrypted(true))
	d.again()
	if l, err := d.folder.ReadDir("."); err != nil || d.read("x") != private {
		t.Fatal(l, err)
	}

	// Something else with that name is not deleted.
	d.Stop()
	mine := filepath.Join(dir, "self", "mine")
	ok(t, os.MkdirAll(mine, 0o700))
	d.start(d.Profile)
	ok(t, d.SetEncrypted(false))
	<-d.Done()
	a, err = d.Restart()
	ok(t, err)
	d.App = a
	if _, err := os.Stat(mine); err != nil || !d.state().Protection.Encrypted || d.read("x") != private {
		t.Fatal(err)
	}
}

// One that never ran has nothing to copy.
func TestEncryptNew(t *testing.T) {
	p, err := profile.OpenWith(profile.At(t.TempDir()), profile.Keys{Store: vault.Given([]byte("a key of the system")), Protect: true})
	ok(t, err)
	_, err = p.NewCode(nil)
	ok(t, err)
	ok(t, Convert(p, true))
	if !p.Storage().Encrypted {
		t.Error("not encrypted")
	}
}
