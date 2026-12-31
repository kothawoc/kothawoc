package app

import (
	"errors"
	"runtime"

	"personalsync/profile"
)

// errNoStore explains what a device without a key store needs.
var errNoStore = errors.New("this device could not start by itself afterwards. Let the system's key store protect it first or, if there is none, use a file with the recovery code: personalsync -key-file FILE")

// Protection is what State shows about it.
type Protection struct {
	profile.Protection
	// Available says whether the system has a key store.
	Available bool `json:"available"`
	// CanEncrypt is false where the system encrypts all files anyway.
	CanEncrypt bool `json:"canEncrypt"`
	// Warning is why the last change did not work.
	Warning string `json:"warning,omitempty"`
}

func (a *App) protection() Protection {
	p := a.Profile
	out := Protection{Protection: p.Protection(), Available: p.KeyStore() != nil, CanEncrypt: runtime.GOOS != "android"}
	if p.Warning != nil {
		out.Warning = p.Warning.Error()
	}
	return out
}

// between does something that is only possible while nothing runs. Whoever
// started the program starts it again, see Again.
func (a *App) between(f func() error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.after != nil {
		return errors.New("it is busy with the last change")
	}
	a.after = f
	a.stop()
	return nil
}

// Again says whether the program should go on after Done, with Restart.
func (a *App) Again() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.after != nil
}

// Restart stops it, does what it stopped for, and starts it again.
func (a *App) Restart() (*App, error) {
	a.Stop()
	p, err := a.Profile.Reopen()
	if err != nil {
		return nil, errors.Join(a.failed, err)
	}
	if a.failed != nil {
		p.Warning = a.failed
	}
	if a.o.Reopened != nil {
		a.o.Reopened(p)
	}
	return Start(p, a.o)
}

// Protect starts or stops using the system's key store.
func (a *App) Protect(on bool) error {
	p := a.Profile
	if on == p.Protection().KeyStore {
		return nil
	}
	if on {
		if p.KeyStore() == nil {
			return errors.New("this system has no key store that can be used")
		}
		return a.between(func() error { return p.Protect(p.KeyStore()) })
	}
	if p.Protection().Encrypted {
		return errors.New("the files are encrypted; switch that off first")
	}
	return a.between(p.Unprotect)
}

// NewCode makes a recovery code. An earlier one no longer works.
func (a *App) NewCode() (string, error) {
	if !a.Profile.Protection().KeyStore {
		return "", errNoStore // it could not start again without the code
	}
	defer a.changed()
	return a.Profile.NewCode(nil)
}

// SetEncrypted encrypts all files, or stores them readable again.
func (a *App) SetEncrypted(on bool) error {
	if a.Profile.Storage().Encrypted == on {
		return nil
	}
	if err := CanConvert(a.Profile, on); err != nil {
		return err
	}
	return a.between(func() error { return Convert(a.Profile, on) })
}
