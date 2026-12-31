package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"personalsync/disk"
	"personalsync/mail/account"
	"personalsync/profile"
)

func TestPasswordOnlyHere(t *testing.T) {
	d := newDev(t, "laptop")
	x := account.Account{Name: "home", Protocol: "imap", Server: "127.0.0.1:1", Security: "tls", User: "me", Folders: []account.Folder{{Remote: "INBOX", Local: "Inbox"}}, Addresses: []string{"me@example.org"}}
	x.Send.Server, x.Send.Security = "127.0.0.1:1", "tls"
	synced := func() (n int) {
		filepath.WalkDir(d.files.Folder(), func(p string, e os.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() {
				if b, _ := os.ReadFile(p); strings.Contains(string(b), "hunter2") {
					n++
				}
			}
			return nil
		})
		return n
	}
	get := func() account.Account {
		l := account.All(d.files, func(name string, err error) { t.Error(name, err) })
		if len(l) != 1 {
			t.Fatal(l)
		}
		return l[0]
	}
	ok(t, d.outside(func(f disk.FS) error { return SaveAccount(d.Profile, f, x, "hunter2", true) }))
	if synced() != 0 || get().Holder != d.Profile.ID || get().Password != "" {
		t.Error("the password is in the synced folder", get())
	}
	if y, err := get().Unlock(d.Profile.ID, d.Profile.MailPassword); err != nil || y.Password != "hunter2" {
		t.Error(y, err)
	}
	if _, err := d.Call(Request{Do: "account.via", Name: "home", ID: d.id()}); err == nil {
		t.Error("another device cannot send")
	}
	d.call(Request{Do: "account.only", Name: "home"})
	if synced() != 1 || get().Password != "hunter2" || get().Holder == d.Profile.ID {
		t.Error("not given to the others", get())
	}
	if _, err := d.Profile.MailPassword("home"); err == nil {
		t.Error("still kept here")
	}
	d.call(Request{Do: "account.only", Name: "home", Yes: true})
	if synced() != 0 || d.accounts()[0].Holder != d.id() {
		t.Error("still in the synced folder")
	}

	d.call(Request{Do: "account.back", Name: "home", Yes: true})
	if get().Back == 0 || !d.accounts()[0].Back || get().Holder != d.Profile.ID {
		t.Error("changes are not sent back", get())
	}

	// Another device cannot change it.
	other, err := profile.Open(t.TempDir())
	ok(t, err)
	if err := d.outside(func(f disk.FS) error { return OnlyHere(other, f, "home", false) }); err == nil {
		t.Error("changed elsewhere")
	}

	// Removed there: forgotten here at the next start.
	ok(t, d.outside(func(f disk.FS) error { return account.Remove(f, "home") }))
	d.forgetPasswords()
	if _, err := d.Profile.MailPassword("home"); err == nil {
		t.Error("not forgotten")
	}
}
