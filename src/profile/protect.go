package profile

import (
	"crypto/ed25519"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"

	"personalsync/disk"
	"personalsync/vault"
)

const (
	vaultFile   = "vault.json"
	storageFile = "storage.json"
	// noVault has been made if the user does not want the key store used.
	noVault = "no_key_store"
)

// Keys unlock a profile.
type Keys struct {
	// Store is the system's key store, if there is one.
	Store vault.KeyStore
	// Code is the recovery code, if it was given.
	Code string
	// Protect starts using Store, if the profile does not yet and the user has
	// not refused it.
	Protect bool
}

// secrets are the profile's files that a vault encrypts.
var secrets = []string{keyFile, passFile, "tls_key.pem", "notes_waiting", "remote_token", "screen_token", "direct_paths", "identity_key", mailPassFile}

// unlock opens the vault, or makes one if that is wanted.
func (p *Profile) unlock() error {
	k := p.keys
	b, err := os.ReadFile(p.path(vaultFile))
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(p.path(noVault)); err == nil || !k.Protect || k.Store == nil {
			return nil
		}
		// A running program would not know the key, and take what is encrypted
		// for content.
		free, err := p.lock()
		if err != nil {
			return nil
		}
		defer free()
		if b, err = os.ReadFile(p.path(vaultFile)); errors.Is(err, fs.ErrNotExist) {
			// It is not worth failing for.
			p.Warning = p.Protect(k.Store)
			return nil
		}
	}
	if err != nil {
		return err
	}
	v, err := vault.Unlock(b, k.Store, k.Code)
	if err != nil {
		return err
	}
	p.vault.Store(v)
	if k.Code != "" && k.Store != nil && k.Protect {
		// The code may have been needed because the key store lost the key.
		if p.vault.Load().UseKeyStore(k.Store) == nil {
			return p.saveVault()
		}
	}
	return nil
}

// Reopen opens the profile again, in the same way.
func (p *Profile) Reopen() (*Profile, error) { return OpenWith(p.place, p.keys) }

// KeyStore is what the profile was opened with.
func (p *Profile) KeyStore() vault.KeyStore { return p.keys.Store }

// CodeGiven says whether the profile is opened with its recovery code.
func (p *Profile) CodeGiven() bool { return p.keys.Code != "" }

func (p *Profile) saveVault() error {
	b, err := p.vault.Load().Marshal()
	if err != nil {
		return err
	}
	return p.replace(vaultFile, string(b))
}

// Protect encrypts the device key and passwords with a key in the key store.
// This and Unprotect need the lock, and the profile must be opened again.
func (p *Profile) Protect(ks vault.KeyStore) error {
	if ks == nil {
		return errors.New("this system has no key store that can be used")
	}
	v := vault.New()
	if p.vault.Load() != nil {
		v = p.vault.Load().Clone()
	}
	if err := v.UseKeyStore(ks); err != nil {
		return err
	}
	return p.adopt(v)
}

func (p *Profile) adopt(v *vault.Vault) error {
	old := p.vault.Load()
	p.vault.Store(v)
	if err := p.saveVault(); err != nil {
		p.vault.Store(old)
		return err
	}
	os.Remove(p.path(noVault))
	if old != nil {
		return nil
	}
	return p.sealSecrets()
}

// NewCode makes a recovery code, which replaces any earlier one. It is given to
// keep, if that is not nil, before anything depends on it. Without a vault it
// makes one, which needs the lock.
func (p *Profile) NewCode(keep func(string) error) (string, error) {
	v := vault.New()
	if p.vault.Load() != nil {
		v = p.vault.Load().Clone()
	}
	code, err := v.NewCode()
	if err == nil && keep != nil {
		err = keep(code)
	}
	if err != nil {
		return "", err
	}
	if p.keys.Code != "" || p.vault.Load() == nil {
		p.keys.Code = code
	}
	return code, p.adopt(v)
}

// Unprotect stores everything readable again.
func (p *Profile) Unprotect() error {
	if p.Storage().Encrypted {
		return errors.New("the files are encrypted; switch that off first")
	}
	if err := os.WriteFile(p.path(noVault), nil, 0o600); err != nil {
		return err
	}
	if p.vault.Load() == nil {
		return nil
	}
	for _, name := range secrets {
		b, err := p.ReadSecret(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = p.replace(name, string(b))
		}
		if err != nil {
			return err
		}
	}
	if err := p.passwords(false); err != nil {
		return err
	}
	id := p.vault.Load().ID()
	if err := os.Remove(p.path(vaultFile)); err != nil {
		return err
	}
	p.vault.Store(nil)
	if ks := p.keys.Store; ks != nil {
		ks.Delete(id)
	}
	return nil
}

// Protection describes how the profile is protected.
type Protection struct {
	KeyStore  bool `json:"keyStore"`  // the system's key store unlocks it
	Code      bool `json:"code"`      // there is a recovery code
	Encrypted bool `json:"encrypted"` // the files are encrypted too
}

func (p *Profile) Protection() Protection {
	if p.vault.Load() == nil {
		return Protection{}
	}
	return Protection{p.vault.Load().HasKeyStore(), p.vault.Load().HasCode(), p.Storage().Encrypted}
}

func (p *Profile) sealSecrets() error {
	for _, name := range secrets {
		b, err := os.ReadFile(p.path(name))
		if err == nil && !vault.IsSealed(b) {
			err = p.WriteSecret(name, b)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return p.passwords(true)
}

// ReadSecret reads a file that may be encrypted.
func (p *Profile) ReadSecret(name string) ([]byte, error) {
	b, err := os.ReadFile(p.path(name))
	if err != nil || !vault.IsSealed(b) {
		return b, err
	}
	if p.vault.Load() == nil {
		return nil, fmt.Errorf("%s is encrypted, and %s is missing", p.path(name), vaultFile)
	}
	if b, err = p.vault.Load().Open(name, b); err != nil {
		return nil, fmt.Errorf("%s: %w", p.path(name), err)
	}
	return b, nil
}

// WriteSecret writes a file for ReadSecret.
func (p *Profile) WriteSecret(name string, b []byte) (err error) {
	if p.vault.Load() != nil {
		if b, err = p.vault.Load().Seal(name, b); err != nil {
			return err
		}
	}
	return p.replace(name, string(b))
}

// RemoveSecret deletes a file, if there is one.
func (p *Profile) RemoveSecret(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := os.Remove(p.path(name)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// newSecret writes a secret, never replacing an existing one.
func (p *Profile) newSecret(name string, b []byte) (err error) {
	if p.vault.Load() != nil {
		if b, err = p.vault.Load().Seal(name, b); err != nil {
			return err
		}
	}
	tmp, err := p.temp(name, string(b))
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return p.settle(tmp, name)
}

// EncodeKey writes a key as OpenSSH does.
func EncodeKey(k ed25519.PrivateKey) ([]byte, error) {
	block, err := ssh.MarshalPrivateKey(k, "")
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(block), nil
}

// Storage says where the profile's larger data is, and how to read it.
type Storage struct {
	Encrypted bool
	// Names of folders, the first two in Profile.Dir and Mail in Profile.State.
	Folder, Index, Mail string
	Groups              string // also in Profile.Dir

	key func(purpose string, size int) ([]byte, error) // nil without a vault
}

type storage struct {
	Encrypted bool `json:"encrypted"`
	// Old has folders that are no longer used, and may still be there.
	Old []string `json:"old,omitempty"`
}

// StorageFor describes the storage with or without encryption, whichever is
// used now. It needs a vault for encryption.
func (p *Profile) StorageFor(encrypted bool) Storage {
	s := Storage{Encrypted: encrypted, Folder: "self", Index: "sync", Mail: "mailserver", Groups: "groups"}
	if encrypted {
		s.Folder, s.Index, s.Mail, s.Groups = s.Folder+".encrypted", s.Index+".encrypted", s.Mail+".encrypted", s.Groups+".encrypted"
	}
	if p.vault.Load() != nil {
		s.key = p.vault.Load().Key
	}
	return s
}

// Storage describes what is used now.
func (p *Profile) Storage() Storage {
	var s storage
	p.Load(storageFile, &s)
	return p.StorageFor(s.Encrypted)
}

// SetStorage switches to the other kind, whose folders must be complete, and
// deletes the ones that were used before.
func (p *Profile) SetStorage(encrypted bool) error {
	if encrypted && p.vault.Load() == nil {
		return errors.New("encryption needs a key")
	}
	old := p.StorageFor(!encrypted)
	s := storage{Encrypted: encrypted, Old: []string{
		filepath.Join(p.Dir, old.Folder), filepath.Join(p.Dir, old.Index), filepath.Join(p.Dir, old.Groups), filepath.Join(p.State, old.Mail),
		filepath.Join(p.State, "phone"), filepath.Join(p.State, "phone-sealed"), // copies that can be made again
	}}
	if err := p.Save(storageFile, s); err != nil {
		return err
	}
	return p.cleanStorage()
}

// cleanStorage finishes what SetStorage may not have. It needs the lock.
func (p *Profile) cleanStorage() error {
	var s storage
	if err := p.Load(storageFile, &s); err != nil || len(s.Old) == 0 {
		return err
	}
	for _, d := range s.Old {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	s.Old = nil
	return p.Save(storageFile, s)
}

// settled makes sure of the state that a crash may have prevented.
func (p *Profile) settled() error {
	if _, err := os.Lstat(p.path(vaultFile)); (err == nil) != (p.vault.Load() != nil) {
		return errors.New("the protection of this profile was just changed, please try again")
	}
	if err := p.cleanStorage(); err != nil {
		return err
	}
	if p.vault.Load() == nil {
		return nil
	}
	return p.sealSecrets()
}

// passwords encrypts those in the synced folder, or makes them readable. It
// has nothing to do if all files are encrypted.
func (p *Profile) passwords(seal bool) error {
	st := p.Storage()
	folder := filepath.Join(p.Dir, st.Folder)
	if _, err := os.Lstat(folder); st.Encrypted || err != nil {
		return nil // or there are none yet
	}
	d, err := st.Disk(folder)
	if err != nil {
		return err
	}
	defer d.Close()
	open, err := disk.Plain(folder)
	if err != nil {
		return err
	}
	defer open.Close()
	return fs.WalkDir(os.DirFS(folder), ".", func(name string, e fs.DirEntry, err error) error {
		if e != nil && e.IsDir() && name != "." && !IsPassword(name+"/") && !strings.HasPrefix(name, ".conflicts") {
			return fs.SkipDir
		}
		if err != nil || !e.Type().IsRegular() || !IsPassword(name) {
			return err
		}
		if seal {
			return d.Rename(name, name)
		}
		i, err1 := d.Lstat(name)
		b, err2 := disk.ReadFile(d, name)
		if err := errors.Join(err1, err2); err != nil {
			return err
		}
		tmp := ".sync/password"
		if err := disk.Put(open, ".sync", tmp, b); err != nil {
			return err
		}
		return errors.Join(open.SetTime(tmp, i.ModTime()), open.Rename(tmp, name))
	})
}

// Disk opens the synced folder, or a copy of it. Without encryption, passwords
// in it are still encrypted if the profile is protected.
func (s Storage) Disk(path string) (disk.FS, error) {
	if s.key == nil {
		return disk.Plain(path)
	}
	k, err := s.key("files", 32)
	if err != nil {
		return nil, err
	}
	if s.Encrypted {
		return disk.Sealed{Key: k}.Open(path)
	}
	return disk.Sealed{Key: k, Only: IsPassword}.Open(path)
}

// IsPassword picks the synced files that are passwords.
func IsPassword(name string) bool {
	return strings.HasPrefix(name, "secrets/") || strings.HasPrefix(name, ".conflicts/secrets/")
}

// IndexDisk opens the index folder, for other files in it than the index.
func (s Storage) IndexDisk(path string) (disk.FS, error) {
	if !s.Encrypted {
		return disk.Plain(path)
	}
	return s.Disk(path)
}

// Lines encrypts the index.
func (s Storage) Lines() (disk.Lines, error) {
	if !s.Encrypted {
		return disk.Lines{}, nil
	}
	k, err := s.key("index", 32)
	return disk.Lines{Key: k}, err
}

// MailDisk opens the mail server's folder. It needs to see the names.
func (s Storage) MailDisk(path string) (disk.FS, error) {
	if !s.Encrypted {
		return disk.Plain(path)
	}
	k, err := s.key("mail files", 32)
	if err != nil {
		return nil, err
	}
	return disk.Sealed{Key: k, Only: func(string) bool { return true }}.Open(path)
}

// MailKey encrypts the mail server's database. It is nil without encryption.
func (s Storage) MailKey() ([]byte, error) {
	if !s.Encrypted {
		return nil, nil
	}
	return s.key("mail index", 64)
}
