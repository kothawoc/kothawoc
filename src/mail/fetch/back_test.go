package fetch

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"personalsync/mail"
	"personalsync/mail/account"
	"personalsync/mail/mailtest"
)

// there lists the provider's mail as "folder: subject flags".
func (p *provider) there(t *testing.T) (out []string) {
	t.Helper()
	f := &Fetcher{TLS: p.client}
	c, err := f.connect(t.Context(), p.account(), func() {})
	ok(t, err)
	defer c.Close()
	boxes, err := c.List("", "*", nil).Collect()
	ok(t, err)
	for _, b := range boxes {
		sel, err := c.Select(b.Mailbox, &imap.SelectOptions{ReadOnly: true}).Wait()
		ok(t, err)
		if sel.NumMessages == 0 {
			continue
		}
		l, err := c.Fetch(imap.SeqSet{{Start: 1, Stop: 0}}, &imap.FetchOptions{Flags: true, Envelope: true}).Collect()
		ok(t, err)
		for _, m := range l {
			var flags []string
			for _, x := range m.Flags {
				if x != `\Recent` {
					flags = append(flags, string(x))
				}
			}
			slices.Sort(flags)
			out = append(out, strings.TrimSpace(b.Mailbox+": "+m.Envelope.Subject+" "+strings.Join(flags, " ")))
		}
	}
	slices.Sort(out)
	return out
}

// round does what a session does until it waits.
func (f *Fetcher) round(t *testing.T, a account.Account) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	p, err := f.load(a)
	ok(t, err)
	pl, err := f.loadPlaces(a)
	ok(t, err)
	c, err := f.connect(ctx, a, func() {})
	ok(t, err)
	defer c.Close()
	for {
		for _, folder := range a.Folders {
			ok(t, f.folder(c, a, folder, p, pl, f.Log))
		}
		worked, err := f.back(c, a, pl, f.Log)
		ok(t, err)
		if !worked {
			break
		}
	}
	if l := f.differ(pl); len(l) > 0 {
		t.Error("still to do:", l)
	}
}

func TestBack(t *testing.T) {
	p := newProvider(t, false, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapUIDPlus: {}, imap.CapSpecialUse: {}, imap.CapListExtended: {}})
	ok(t, p.user.Create("Bin", &imap.CreateOptions{SpecialUse: []imap.MailboxAttr{imap.MailboxAttrTrash}}))
	ok(t, p.user.Create("work", nil))
	a := p.account()
	a.Folders = append(a.Folders, account.Folder{Remote: "Kept", Local: "Archive"})
	ok(t, p.user.Create("Kept", nil))
	check := func(what string, want ...string) {
		t.Helper()
		want = slices.Clone(want)
		slices.Sort(want)
		if got := p.there(t); !slices.Equal(got, want) {
			t.Fatalf("%s:\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	p.add("INBOX", "old")
	d, f := newDevice(t, 1, p.client)
	e, g := newDevice(t, 2, p.client) // another device of the user
	both := func() {
		t.Helper()
		ok(t, d.Sync.Sync())
		f.round(t, a)
		e.Pull(d)
		ok(t, e.Sync.Sync())
		g.round(t, a)
		d.Pull(e)
		ok(t, d.Sync.Sync())
	}
	ok(t, f.once(t, a))
	ok(t, d.Sync.Sync())
	ok(t, d.Flag("Inbox", "old", `\Seen`, true))
	ok(t, d.Sync.Sync())
	ok(t, f.once(t, a))
	check("not wanted yet", "INBOX: old")

	a.Back = time.Now().UnixMilli()
	for _, s := range []string{"one", "two", "three", "four", "five"} {
		p.add("INBOX", s)
	}
	both()
	check("from before", "INBOX: five", "INBOX: four", "INBOX: old", "INBOX: one", "INBOX: three", "INBOX: two")

	ok(t, d.Flag("Inbox", "one", `\Seen`, true))
	ok(t, d.Flag("Inbox", "two", `\Flagged`, true))
	ok(t, d.Flag("Inbox", "two", "$label1", true)) // stays here
	both()
	check("flags", "INBOX: five", "INBOX: four", "INBOX: old", `INBOX: one \Seen`, "INBOX: three", `INBOX: two \Flagged`)
	ok(t, e.Flag("Inbox", "one", `\Seen`, false))
	e.Pull(d)
	both()
	both()
	check("flag taken away on the other", "INBOX: five", "INBOX: four", "INBOX: old", "INBOX: one", "INBOX: three", `INBOX: two \Flagged`)

	// To a folder that is fetched as well, one by name, and one by its use.
	ok(t, d.CreateFolder("Archive"))
	ok(t, d.Move("Inbox", "one", "Archive"))
	ok(t, d.CreateFolder("Work"))
	ok(t, d.Move("Inbox", "three", "Work"))
	ok(t, d.Move("Inbox", "two", "Trash"))
	ok(t, d.CreateFolder("Only here"))
	ok(t, d.Move("Inbox", "five", "Only here"))
	both()
	both()
	moved := []string{`Bin: two \Flagged`, "INBOX: five", "INBOX: four", "INBOX: old", "Kept: one", "work: three"}
	check("moved", moved...)
	for _, x := range []*mailtest.Device{d, e} {
		l, err := x.View()
		ok(t, err)
		n := 0
		for _, s := range l {
			if strings.Contains(s, ": ") {
				n++
			}
		}
		if n != 6 || !slices.ContainsFunc(l, func(s string) bool { return strings.HasPrefix(s, "Archive: one") }) {
			t.Fatal("not every message once:", l)
		}
	}

	// Emptying the trash here deletes nothing there.
	ok(t, d.Delete("Trash", "two"))
	both()
	check("trash emptied", moved...)

	// Back again, and by copying and deleting, as some programs do.
	ok(t, d.Move("Archive", "one", "Inbox"))
	ok(t, d.Copy("Inbox", "four", "Work"))
	ok(t, d.Sync.Sync())
	ok(t, d.Delete("Inbox", "four"))
	both()
	check("moved back, copied", `Bin: two \Flagged`, "INBOX: five", "INBOX: old", "INBOX: one", "work: four", "work: three")

	// Deleted at once.
	ok(t, d.Delete("Inbox", "one"))
	both()
	check("deleted", `Bin: two \Flagged`, "Bin: one", "INBOX: five", "INBOX: old", "work: four", "work: three")

	// At most what the user did last, if it was off meanwhile.
	// The other device does not notice that.
	a.Back = 0
	f.round(t, a)
	ok(t, d.Move("Inbox", "old", "Trash"))
	ok(t, d.Sync.Sync())
	time.Sleep(5 * time.Millisecond)
	a.Back = time.Now().UnixMilli()
	both()
	check("changed while it was off", `Bin: two \Flagged`, "Bin: one", "INBOX: five", "INBOX: old", "work: four", "work: three")
}

func TestSpecial(t *testing.T) {
	pl := &places{boxes: []*imap.ListData{{Mailbox: "INBOX", Delim: '.'}, {Mailbox: "INBOX.Spam", Delim: '.'}, {Mailbox: "Trash"},
		{Mailbox: "[Gmail]/Papierkorb", Delim: '/', Attrs: []imap.MailboxAttr{"\\hasNoChildren", "\\trash"}}}}
	for attr, want := range map[imap.MailboxAttr]string{imap.MailboxAttrTrash: "[Gmail]/Papierkorb", imap.MailboxAttrJunk: "INBOX.Spam", imap.MailboxAttrArchive: ""} {
		if got, err := (&Fetcher{}).special(nil, pl, attr); got != want || err != nil {
			t.Error(attr, got, err)
		}
	}
}

// If nearly everything is gone here, that is a mishap.
func TestBackBrake(t *testing.T) {
	p := newProvider(t, false, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapUIDPlus: {}})
	ok(t, p.user.Create("Trash", &imap.CreateOptions{SpecialUse: []imap.MailboxAttr{imap.MailboxAttrTrash}}))
	for i := range 60 {
		p.add("INBOX", fmt.Sprint(i))
	}
	d, f := newDevice(t, 1, p.client)
	a := p.account()
	a.Back = 1
	f.round(t, a)
	for _, r := range d.Files.List(mail.Root + "/state") {
		ok(t, d.Files.Remove(r.Path, nil))
	}
	f.round(t, a)
	for _, s := range p.there(t) {
		if !strings.HasPrefix(s, "INBOX") {
			t.Fatal(s)
		}
	}
	if n := len(p.there(t)); n != 60 {
		t.Error(n)
	}
}

// A server that cannot move safely, and numbers that mean something else now.
func TestBackCareful(t *testing.T) {
	p := newProvider(t, false, imap.CapSet{imap.CapIMAP4rev1: {}})
	ok(t, p.user.Create("Trash", nil))
	p.add("INBOX", "one")
	d, f := newDevice(t, 1, p.client)
	a := p.account()
	a.Back = 1
	f.round(t, a)
	ok(t, d.Sync.Sync())
	ok(t, d.Move("Inbox", "one", "Trash"))
	ok(t, d.Flag("Trash", "one", `\Seen`, true))
	ok(t, d.Sync.Sync())
	f.round(t, a)
	if l := p.there(t); !slices.Equal(l, []string{`INBOX: one \Seen`}) {
		t.Error(l)
	}

	p.add("INBOX", "two")
	f.round(t, a)
	ok(t, d.Sync.Sync())
	pl, err := f.loadPlaces(a)
	ok(t, err)
	for _, x := range pl.of {
		x.UID = 3 - x.UID // as if the server had mixed them up
		pl.changed = true
	}
	ok(t, f.savePlaces(a, pl))
	ok(t, d.Flag("Inbox", "two", `\Flagged`, true))
	ok(t, d.Sync.Sync())
	f.round(t, a)
	if l := p.there(t); !slices.Equal(l, []string{`INBOX: one \Seen`, "INBOX: two"}) {
		t.Error("changed another message:", l)
	}
}

// While it waits for new mail.
func TestBackAtOnce(t *testing.T) {
	p := newProvider(t, false, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIdle: {}})
	p.add("INBOX", "one")
	d, f := newDevice(t, 1, p.client)
	f.Every = time.Hour
	a := p.account()
	a.Back = 1
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { f.keep(ctx, a); close(done) }()
	defer func() { stop(); <-done }()
	until(t, func() bool { return len(d.Files.List(mail.Root+"/state")) == 1 })
	ok(t, d.Sync.Sync())
	time.Sleep(300 * time.Millisecond)
	ok(t, d.Flag("Inbox", "one", `\Seen`, true))
	ok(t, d.Sync.Sync())
	until(t, func() bool { return slices.Equal(p.there(t), []string{`INBOX: one \Seen`}) })
	time.Sleep(300 * time.Millisecond)
	p.add("INBOX", "two")
	until(t, func() bool { return len(d.Files.List(mail.Root+"/state")) == 2 })
	if n := p.logins.Load(); n > 40 {
		t.Error("logged in", n, "times")
	}
}
