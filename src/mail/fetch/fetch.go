// Package fetch copies mail from accounts elsewhere into the synced files. It
// never changes anything on the other server.
package fetch

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net"
	"reflect"
	"sync"
	"time"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/mail"
	"personalsync/mail/account"
	"personalsync/store"
)

// Fetcher fetches for all accounts.
type Fetcher struct {
	Files *store.Store
	Self  identity.ID
	// Password returns one that only this device has.
	Password func(account string) (string, error)
	// Progress is a folder for how far each account has been read. It only
	// saves time: known messages are recognised without it.
	Progress disk.FS
	Log      *slog.Logger
	// Every is how often to look. Default 5 minutes. Most IMAP servers also
	// tell at once when there is new mail in the first folder.
	Every time.Duration
	Tor   account.Dialer // for accounts that want it
	// Look, if set, sees each new message. If it returns true the message is
	// here already, because it also came directly. Otherwise it has tags for it.
	Look func(content []byte, folder string) (twice bool, tags []string)
	// Wakes, if set, gives a channel that is closed when the device wakes up. Links
	// to servers may be dead then, without anybody having said so.
	Wakes func() <-chan struct{}
	TLS   *tls.Config // for tests
}

const (
	largest   = 100 << 20 // bytes; larger messages are left where they are
	quiet     = 2 * time.Minute
	loginWait = 30 * time.Minute // repeated wrong passwords can lock an account
)

var networkBack = 3 * time.Second // how long a network takes after waking up; changed by tests

var errLogin = errors.New("login refused")

// Run fetches until ctx ends, also for accounts that are added or changed.
func (f *Fetcher) Run(ctx context.Context) {
	type running struct {
		account.Account
		stop func()
	}
	now := map[string]running{}
	var wg sync.WaitGroup
	defer wg.Wait()
	warned := map[string]string{}
	for {
		changed := f.Files.Changed()
		want := map[string]account.Account{}
		warn := func(name string, err error) {
			if msg := err.Error(); warned[name] != msg {
				f.Log.Warn("cannot use mail account", "account", name, "err", err)
				warned[name] = msg
			}
		}
		for _, a := range account.All(f.Files, warn) {
			if a.Protocol != "" && a.Holder != (identity.ID{}) && a.Holder != f.Self {
				delete(warned, a.Name)
				continue // that one fetches
			}
			a, err := a.Unlock(f.Self, f.Password)
			if err != nil {
				warn(a.Name, err)
				continue
			}
			delete(warned, a.Name)
			if a.Protocol != "" {
				want[a.Name] = a
			}
		}
		for name, r := range now {
			if a, ok := want[name]; !ok || !reflect.DeepEqual(a, r.Account) {
				r.stop()
				delete(now, name)
			}
		}
		for name, a := range want {
			if _, ok := now[name]; !ok {
				actx, stop := context.WithCancel(ctx)
				now[name] = running{a, stop}
				wg.Go(func() { f.keep(actx, a) })
			}
		}
		select {
		case <-ctx.Done():
			for _, r := range now {
				r.stop()
			}
			return
		case <-changed:
			wait(ctx, time.Second) // an account is two files
		}
	}
}

func wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// calm is how long to wait after a change here, before it is sent.
func (f *Fetcher) calm() time.Duration { return min(2*time.Second, f.every()) }

func (f *Fetcher) every() time.Duration {
	if f.Every > 0 {
		return f.Every
	}
	return 5 * time.Minute
}

// keep fetches for one account again and again.
func (f *Fetcher) keep(ctx context.Context, a account.Account) {
	log := f.Log.With("account", a.Name)
	const first = 15 * time.Second
	pause := first
	for ctx.Err() == nil {
		began := time.Now()
		var woken <-chan struct{}
		if f.Wakes != nil {
			woken = f.Wakes()
		}
		sctx, stop := context.WithCancel(ctx)
		go func() {
			select {
			case <-woken:
				stop()
			case <-sctx.Done():
			}
		}()
		err := f.session(sctx, a, log)
		again := sctx.Err() != nil && !errors.Is(err, errLogin)
		stop()
		if ctx.Err() != nil {
			return
		}
		if again {
			pause = first
			wait(ctx, networkBack)
			continue
		}
		next := f.every()
		if err != nil {
			if time.Since(began) > 5*time.Minute {
				pause = first // it worked for a while
			}
			next = pause
			pause = min(pause*2, 15*time.Minute)
			if errors.Is(err, errLogin) {
				next = loginWait
			}
			log.Warn("cannot fetch mail, will try again", "in", next, "err", err)
		} else {
			pause = first
		}
		if errors.Is(err, errLogin) {
			woken = nil
		}
		// The random part stops devices asking at the same moment.
		select {
		case <-ctx.Done():
		case <-woken:
			pause = first
			wait(ctx, networkBack)
		case <-time.After(next + rand.N(next/10+1)):
		}
	}
}

func (f *Fetcher) session(ctx context.Context, a account.Account, log *slog.Logger) error {
	p, err := f.load(a)
	if err != nil {
		return err
	}
	if a.Protocol == "pop3" {
		return f.pop3(ctx, a, p, log)
	}
	return f.imap(ctx, a, p, log)
}

// Check logs in and describes what is there, without fetching anything.
func Check(ctx context.Context, a account.Account, tor account.Dialer) ([]string, error) {
	f := &Fetcher{Tor: tor}
	if a.Protocol == "pop3" {
		return f.checkPOP3(ctx, a)
	}
	return f.checkIMAP(ctx, a)
}

func (f *Fetcher) dial(ctx context.Context, a account.Account) (net.Conn, *tls.Config, error) {
	conn, conf, err := a.Dial(ctx, a.Server, a.Security, f.TLS, f.Tor)
	if err != nil {
		return nil, nil, err
	}
	return &limited{conn}, conf, nil
}

// limited never waits forever for a server that has gone away.
type limited struct{ net.Conn }

func (c *limited) SetReadDeadline(t time.Time) error {
	if t.IsZero() {
		t = time.Now().Add(idleFor + quiet)
	}
	return c.Conn.SetReadDeadline(t)
}

// progress is how far an account has been read.
type progress struct {
	Folders map[string]position `json:"folders,omitempty"` // IMAP
	Seen    map[string]bool     `json:"seen,omitempty"`    // POP3: the server's message IDs
	Days    int                 `json:"days,omitempty"`    // the limit that was used
	Back    int64               `json:"back,omitempty"`    // as in the account, when places were noted
}

type position struct {
	Validity uint32 `json:"validity"`
	Next     uint32 `json:"next"`
}

func progressFile(a account.Account) string { return "fetched-" + a.ID() + ".json" }

func (f *Fetcher) load(a account.Account) (*progress, error) {
	p := &progress{}
	b, err := disk.ReadFile(f.Progress, progressFile(a))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil && json.Unmarshal(b, p) != nil {
		p = &progress{} // damaged; starting again is safe
	}
	if p.Days != a.Days {
		if p.Days != 0 && (a.Days == 0 || a.Days > p.Days) {
			p = &progress{} // older mail is wanted now
		}
		p.Days = a.Days
	}
	if p.Back != a.Back {
		if a.Back != 0 {
			// Look at all messages again, to find out where they are.
			p.Folders = nil
			if err := f.Progress.Remove(placesFile(a)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
		p.Back = a.Back
	}
	if p.Folders == nil {
		p.Folders = map[string]position{}
	}
	if p.Seen == nil {
		p.Seen = map[string]bool{}
	}
	return p, nil
}

func (f *Fetcher) save(a account.Account, p *progress) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return disk.Put(f.Progress, ".", progressFile(a), b)
}

// since is the time from which mail is wanted.
func since(a account.Account) time.Time {
	if a.Days == 0 {
		return time.Time{}
	}
	return time.Now().AddDate(0, 0, -a.Days)
}

func (f *Fetcher) look(content []byte, folder string) (twice bool, tags []string) {
	if f.Look == nil {
		return false, nil
	}
	return f.Look(content, folder)
}

func key(a account.Account, remote string, header []byte) string {
	return mail.Incoming(a.Source()+"\n"+remote, header)
}
