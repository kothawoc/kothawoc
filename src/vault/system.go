package vault

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/zalando/go-keyring"
)

const service = "PersonalSync"

// wait is long enough to type the password of a wallet.
const wait = 2 * time.Minute

// System returns the key store of this system, or nil if there is none. On
// Linux it is whatever provides the Secret Service: GNOME Keyring, KWallet,
// KeePassXC and others.
func System() KeyStore {
	switch runtime.GOOS {
	case "android":
		return nil // the app passes the key, see Given
	case "linux", "freebsd", "openbsd", "netbsd":
		if !HasSession() {
			return nil
		}
	}
	return system{}
}

// HasSession says whether there is a D-Bus for the user's programs. Without
// this check, the library would start one of its own.
func HasSession() bool {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return true
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	_, err := os.Stat(filepath.Join(dir, "bus"))
	return dir != "" && err == nil
}

type system struct{}

// within gives up on a wallet that nobody unlocks.
func within[T any](f func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	c := make(chan result, 1)
	go func() {
		v, err := f()
		c <- result{v, err}
	}()
	select {
	case r := <-c:
		return r.v, r.err
	case <-time.After(wait):
		var none T
		return none, errors.New("the system's key store did not answer. Is it waiting for a password?")
	}
}

func (system) Get(id string) ([]byte, error) {
	s, err := within(func() (string, error) { return keyring.Get(service, id) })
	if errors.Is(err, keyring.ErrNotFound) {
		return nil, ErrNoKey
	}
	if err != nil {
		return nil, fmt.Errorf("the system's key store: %w", err)
	}
	k, err := base64.StdEncoding.DecodeString(s)
	if err == nil && len(k) != size { // KWallet does this if it was stopped too early
		return nil, ErrNoKey
	}
	return k, err
}

func (system) Set(id string, key []byte) error {
	_, err := within(func() (any, error) {
		return nil, keyring.Set(service, id, base64.StdEncoding.EncodeToString(key))
	})
	if err != nil {
		return fmt.Errorf("the system's key store: %w", err)
	}
	waitForWallet()
	return nil
}

// waitForWallet gives KWallet the time to write a new key to disk. It only does
// that after 5 seconds, and until then a power cut would lose the key.
func waitForWallet() {
	if runtime.GOOS != "linux" {
		return
	}
	c, err := dbus.SessionBus()
	if err != nil {
		return
	}
	for _, name := range []string{"org.kde.kwalletd6", "org.kde.kwalletd5"} {
		var has bool
		if c.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, name).Store(&has) == nil && has {
			time.Sleep(7 * time.Second)
			return
		}
	}
}

func (system) Delete(id string) error {
	_, err := within(func() (any, error) { return nil, keyring.Delete(service, id) })
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

// Given is a key that something else keeps, such as Android's own code.
type Given []byte

func (g Given) Get(string) ([]byte, error) { return g, nil }
func (g Given) Set(string, []byte) error   { return errors.New("the key cannot be changed") }
func (g Given) Delete(string) error        { return nil }
