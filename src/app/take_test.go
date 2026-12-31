package app

import (
	"testing"

	"personalsync/disk"
	"personalsync/mail/account"
	"personalsync/mail/send"
)

func TestTakeMail(t *testing.T) {
	a, b := linked(t)
	x := account.Account{Name: "home", Protocol: "imap", Server: "127.0.0.1:1", Security: "tls", User: "me", Folders: []account.Folder{{Remote: "INBOX", Local: "Inbox"}}, Addresses: []string{"anna@example.org"}}
	x.Send.Server, x.Send.Security, x.Send.Device = "127.0.0.1:1", "tls", b.Profile.ID
	ok(t, a.outside(func(f disk.FS) error { return account.Save(f, x, "secret") }))
	until(t, "known", func() bool { return len(a.accounts()) == 1 })
	b.Stop()
	until(t, "b is away", func() bool { return len(a.node.Links()) == 0 })
	it, err := a.sender.Add("", []string{"olga@example.net"}, []byte("From: anna@example.org\r\nTo: olga@example.net\r\nSubject: Hi\r\n\r\nHi\r\n"))
	ok(t, err)
	until(t, "offered", func() bool { l := a.outbox(); return len(l) == 1 && l[0].Take != "" })
	a.call(Request{Do: "outbox.take", ID: it.ID})
	until(t, "taken", func() bool { l := send.List(a.files); return len(l) == 1 && l[0].Answer.Device == a.Profile.ID })
	if l := a.outbox(); l[0].Take != "" {
		t.Error("still offered", l)
	}
	if _, err := a.Call(Request{Do: "outbox.take", ID: it.ID}); err == nil {
		t.Error("taken twice")
	}
}
