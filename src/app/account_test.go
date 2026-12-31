package app

import (
	"strings"
	"testing"

	"personalsync/disk"
	"personalsync/mail/account"
)

// One that is only used through Tor is never tried in another way.
func TestCheckAccount(t *testing.T) {
	d := somebody(t, "Anna")
	x := account.Account{Name: "far", Protocol: "imap", Server: "mail.example.org:993", Security: "tls", User: "me", Folders: []account.Folder{{Remote: "INBOX", Local: "Inbox"}}, Tor: true, Addresses: []string{"me@example.org"}}
	x.Send.Server, x.Send.Security = "mail.example.org:465", "tls"
	ok(t, d.outside(func(f disk.FS) error { return account.Save(f, x, "secret") }))
	until(t, "known", func() bool { return len(d.accounts()) == 1 })
	c := d.call(Request{Do: "account.check", Name: "far"}).(AccountCheck)
	if !strings.Contains(c.Fetching, "Tor") || !strings.Contains(c.Sending, "Tor") {
		t.Errorf("%+v", c)
	}
	if _, err := d.Call(Request{Do: "account.check", Name: "none"}); err == nil {
		t.Error("checked nothing")
	}
}
