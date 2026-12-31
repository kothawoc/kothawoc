// Package vault keeps one random key for a profile, from which the keys for
// everything else are made. The key itself is stored encrypted, once for each
// way to unlock it: with the system's key store, and with a recovery code.
package vault

import (
	"bytes"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/chacha20poly1305"

	"personalsync/disk"
)

// KeyStore is where a system keeps passwords for the user, such as a wallet
// that is unlocked with the login.
type KeyStore interface {
	// Get returns ErrNoKey if the store works but does not have it.
	Get(id string) ([]byte, error)
	Set(id string, key []byte) error
	Delete(id string) error
}

var (
	ErrNoKey  = errors.New("the key is not in the system's key store")
	ErrLocked = errors.New("locked: the system's key store is needed, or the recovery code")
	ErrCode   = errors.New("that is not the recovery code of this profile")
)

const (
	size      = 32
	codeBytes = 20
)

// File is what is stored. It is of no use without a key store or code.
type File struct {
	ID string `json:"id"` // of the key in the key store
	// The key, encrypted with one from the key store, and with the code.
	KeyStore []byte `json:"keyStore,omitempty"`
	Code     []byte `json:"code,omitempty"`
}

// Vault is unlocked.
type Vault struct {
	file File
	key  []byte
}

// New makes a vault that nothing can unlock yet.
func New() *Vault {
	v := &Vault{file: File{ID: strings.ToLower(rand.Text()[:16])}, key: make([]byte, size)}
	rand.Read(v.key)
	return v
}

// Unlock tries the key store and then the code. Either may be missing.
func Unlock(b []byte, ks KeyStore, code string) (*Vault, error) {
	v := &Vault{}
	if err := json.Unmarshal(b, &v.file); err != nil {
		return nil, err
	}
	var why error
	if v.file.KeyStore != nil && ks != nil {
		k, err := ks.Get(v.file.ID)
		if err == nil {
			if v.key, err = open(k, v.file.ID, v.file.KeyStore); err == nil {
				return v, nil
			}
		}
		why = err
	}
	if v.file.Code != nil && code != "" {
		k, err := v.codeKey(code)
		if err != nil {
			return nil, err
		}
		if v.key, err = open(k, v.file.ID, v.file.Code); err != nil {
			return nil, ErrCode
		}
		return v, nil
	}
	if why != nil {
		return nil, fmt.Errorf("%w (%w)", ErrLocked, why)
	}
	return nil, ErrLocked
}

// Clone returns a copy that can be changed.
func (v *Vault) Clone() *Vault {
	c := *v
	return &c
}

// Marshal returns what to store. It has to be stored after each change.
func (v *Vault) Marshal() ([]byte, error) {
	b, err := json.MarshalIndent(v.file, "", "  ")
	return append(b, '\n'), err
}

// ID is the key's name in the key store.
func (v *Vault) ID() string { return v.file.ID }

func (v *Vault) HasKeyStore() bool { return v.file.KeyStore != nil }
func (v *Vault) HasCode() bool     { return v.file.Code != nil }

// UseKeyStore lets ks unlock it from now on.
func (v *Vault) UseKeyStore(ks KeyStore) error {
	k, err := ks.Get(v.file.ID)
	if errors.Is(err, ErrNoKey) {
		k = make([]byte, size)
		rand.Read(k)
		if err = ks.Set(v.file.ID, k); err == nil {
			// Some accept a password and do not keep it.
			var got []byte
			if got, err = ks.Get(v.file.ID); err == nil && !bytes.Equal(got, k) {
				err = errors.New("the key store returned something else")
			}
		}
	}
	if err != nil {
		return err
	}
	v.file.KeyStore, err = seal(k, v.file.ID, v.key)
	return err
}

// NewCode makes a recovery code. An earlier one no longer works.
func (v *Vault) NewCode() (string, error) {
	b := make([]byte, codeBytes)
	rand.Read(b)
	code := base32.StdEncoding.EncodeToString(b)
	k, err := v.codeKey(code)
	if err != nil {
		return "", err
	}
	if v.file.Code, err = seal(k, v.file.ID, v.key); err != nil {
		return "", err
	}
	var parts []string
	for i := 0; i < len(code); i += 4 {
		parts = append(parts, code[i:i+4])
	}
	return strings.Join(parts, "-"), nil
}

// codeKey makes a key from a code as it was typed. It is random and long, so
// unlike with a password nothing has to slow down guessing.
func (v *Vault) codeKey(code string) ([]byte, error) {
	code = strings.Map(func(r rune) rune {
		switch r {
		case '0':
			return 'O'
		case '1':
			return 'I'
		case '8':
			return 'B'
		case '-', ' ', '\n', '\r', '\t':
			return -1
		}
		return r
	}, strings.ToUpper(code))
	b, err := base32.StdEncoding.DecodeString(code)
	if err != nil || len(b) != codeBytes {
		return nil, ErrCode
	}
	return disk.Derive(b, []byte(v.file.ID), "recovery code", size)
}

// Key makes the key for one purpose.
func (v *Vault) Key(purpose string, size int) ([]byte, error) {
	return disk.Derive(v.key, []byte(v.file.ID), purpose, size)
}

const sealed = "personalsync-sealed-1 "

// IsSealed says whether b came from Seal.
func IsSealed(b []byte) bool { return bytes.HasPrefix(b, []byte(sealed)) }

// Seal encrypts a small file. It can only be opened with the same name.
func (v *Vault) Seal(name string, b []byte) ([]byte, error) {
	k, err := v.Key("secrets", size)
	if err != nil {
		return nil, err
	}
	c, err := seal(k, name, b)
	return []byte(sealed + base64.StdEncoding.EncodeToString(c) + "\n"), err
}

func (v *Vault) Open(name string, b []byte) ([]byte, error) {
	k, err := v.Key("secrets", size)
	if err != nil {
		return nil, err
	}
	c, err := base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(string(b), sealed)))
	if err != nil {
		return nil, disk.ErrDamaged
	}
	return open(k, name, c)
}

func seal(key []byte, name string, b []byte) ([]byte, error) {
	c, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	n := make([]byte, c.NonceSize())
	rand.Read(n)
	return c.Seal(n, n, b, []byte(name)), nil
}

func open(key []byte, name string, b []byte) ([]byte, error) {
	c, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	if len(b) < c.NonceSize() {
		return nil, disk.ErrDamaged
	}
	out, err := c.Open(nil, b[:c.NonceSize()], b[c.NonceSize():], []byte(name))
	if err != nil {
		return nil, disk.ErrDamaged
	}
	return out, nil
}
