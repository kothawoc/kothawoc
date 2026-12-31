package profile

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"personalsync/disk"
	"personalsync/vault"
)

type memory map[string][]byte

func (m memory) Get(id string) ([]byte, error) {
	if k, ok := m[id]; ok {
		return k, nil
	}
	return nil, vault.ErrNoKey
}
func (m memory) Set(id string, k []byte) error { m[id] = k; return nil }
func (m memory) Delete(id string) error        { delete(m, id); return nil }

type broken struct{}

func (broken) Get(string) ([]byte, error) { return nil, errors.New("no wallet") }
func (broken) Set(string, []byte) error   { return errors.New("no wallet") }
func (broken) Delete(string) error        { return errors.New("no wallet") }

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func sealedFiles(t *testing.T, dir string) (n int) {
	t.Helper()
	for _, name := range []string{keyFile, passFile} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		ok(t, err)
		if vault.IsSealed(b) {
			n++
		}
	}
	return n
}

func TestProtect(t *testing.T) {
	dir, ks := t.TempDir(), memory{}
	old := open(t, dir)
	pass, err := old.AppPassword()
	ok(t, err)
	secret := filepath.Join(dir, "self", "secrets", "mail", "work")
	ok(t, os.MkdirAll(filepath.Dir(secret), 0o700))
	ok(t, os.WriteFile(secret, []byte("mail password"), 0o600))
	keys := Keys{Store: ks, Protect: true}

	// Not while a program runs that does not know about it.
	unlock, err := old.Lock()
	ok(t, err)
	_, err = OpenWith(At(dir), keys)
	ok(t, err)
	if len(ks) != 0 || sealedFiles(t, dir) != 0 {
		t.Fatal("changed under a running program")
	}
	ok(t, unlock())

	p, err := OpenWith(At(dir), keys)
	ok(t, err)
	if p.Warning != nil || p.ID != old.ID || len(ks) != 1 || sealedFiles(t, dir) != 2 {
		t.Fatal(p.Warning, len(ks), sealedFiles(t, dir))
	}
	if got, err := p.AppPassword(); err != nil || got != pass {
		t.Fatal(got, err)
	}
	read := func(p *Profile) string {
		d, err := p.Storage().Disk(filepath.Join(dir, "self"))
		ok(t, err)
		defer d.Close()
		b, err := disk.ReadFile(d, "secrets/mail/work")
		ok(t, err)
		return string(b)
	}
	if b, _ := os.ReadFile(secret); bytes.Contains(b, []byte("mail password")) || read(p) != "mail password" {
		t.Fatalf("%q, %q", b, read(p))
	}
	// One that was opened before cannot run.
	if _, err := old.Lock(); err == nil {
		t.Fatal("an unprotected copy may run")
	}
	// Without the key nothing opens, and nothing is replaced.
	for _, k := range []Keys{{}, {Store: memory{}, Protect: true}, {Store: broken{}, Protect: true}} {
		if _, err := OpenWith(At(dir), k); !errors.Is(err, vault.ErrLocked) {
			t.Fatal(err)
		}
	}
	code, err := p.NewCode(nil)
	ok(t, err)
	lost := memory{}
	if q, err := OpenWith(At(dir), Keys{Store: lost, Code: code, Protect: true}); err != nil || q.ID != p.ID || len(lost) != 1 {
		t.Fatal(err, len(lost))
	}
	if q, err := OpenWith(At(dir), Keys{Store: lost}); err != nil || q.ID != p.ID {
		t.Fatal("the new key store does not work:", err)
	}

	p, err = OpenWith(At(dir), Keys{Store: lost, Protect: true})
	ok(t, err)
	unlock, err = p.Lock()
	ok(t, err)
	ok(t, p.Unprotect())
	ok(t, unlock())
	if b, _ := os.ReadFile(secret); string(b) != "mail password" || sealedFiles(t, dir) != 0 || len(lost) != 0 {
		t.Fatalf("%q", b)
	}
	// It stays off.
	if p, err = OpenWith(At(dir), Keys{Store: lost, Protect: true}); err != nil || p.ID != old.ID || sealedFiles(t, dir) != 0 {
		t.Fatal(err)
	}
}

func TestBrokenKeyStore(t *testing.T) {
	dir := t.TempDir()
	p, err := OpenWith(At(dir), Keys{Store: broken{}, Protect: true})
	ok(t, err)
	if p.Warning == nil {
		t.Error("no warning")
	}
	if open(t, dir).ID != p.ID {
		t.Error("not usable without the key store")
	}
}

func TestLostVault(t *testing.T) {
	dir, ks := t.TempDir(), memory{}
	_, err := OpenWith(At(dir), Keys{Store: ks, Protect: true})
	ok(t, err)
	key, _ := os.ReadFile(filepath.Join(dir, keyFile))
	ok(t, os.Remove(filepath.Join(dir, vaultFile)))
	for _, k := range []Keys{{}, {Store: ks, Protect: true}} {
		if _, err := OpenWith(At(dir), k); err == nil {
			t.Error("opened without the vault")
		}
	}
	if now, _ := os.ReadFile(filepath.Join(dir, keyFile)); !bytes.Equal(now, key) {
		t.Error("the key was replaced")
	}
}
