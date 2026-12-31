package fetch

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/mail/account"
)

// Only the device with the password fetches.
func TestHolder(t *testing.T) {
	p := newProvider(t, false, imap.CapSet{imap.CapIMAP4rev1: {}})
	p.add("INBOX", "one")
	for n := byte(1); n <= 2; n++ {
		d, f := newDevice(t, n, p.client)
		f.Self = identity.ID{n}
		a := p.account()
		password := a.Password
		a.Password, a.Holder = "", identity.ID{1}
		f.Password = func(string) (string, error) { return password, nil }
		folder, err := disk.Plain(d.Files.Folder())
		ok(t, err)
		ok(t, account.Save(folder, a, ""))
		ok(t, folder.Close())
		ok(t, d.Files.Scan(t.Context()))
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() { f.Run(ctx) })
		if n == 1 {
			until(t, func() bool { return len(messages(t, d)) == 1 })
			if p.logins.Load() == 0 {
				t.Error("not from the provider")
			}
		} else if time.Sleep(500 * time.Millisecond); len(messages(t, d)) > 0 {
			t.Error("fetched without the password")
		}
		cancel()
		wg.Wait()
	}
}
