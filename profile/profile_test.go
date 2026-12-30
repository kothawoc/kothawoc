package profile

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func open(t *testing.T, dir string) *Profile {
	t.Helper()
	p, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestKeyIsKeptAndPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a")
	p := open(t, dir)
	if open(t, dir).ID != p.ID {
		t.Fatal("key changed on reopening")
	}
	for name, want := range map[string]os.FileMode{"": 0o700, keyFile: 0o600} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Errorf("%q has mode %o, want %o", name, st.Mode().Perm(), want)
		}
	}
	if open(t, t.TempDir()).ID == p.ID {
		t.Fatal("two profiles share a key")
	}
}

func TestConcurrentFirstOpen(t *testing.T) {
	dir := t.TempDir()
	ps := make([]*Profile, 8)
	var wg sync.WaitGroup
	for i := range ps {
		wg.Go(func() { ps[i], _ = Open(dir) })
	}
	wg.Wait()
	for _, p := range ps {
		if p == nil || p.ID != ps[0].ID {
			t.Fatal("processes disagree about the device key")
		}
	}
}

func TestDamagedKeyIsNotReplaced(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, keyFile)
	os.WriteFile(file, []byte("damaged"), 0o600)
	if _, err := Open(dir); err == nil {
		t.Fatal("opened with a damaged key")
	}
	if b, _ := os.ReadFile(file); string(b) != "damaged" {
		t.Fatal("damaged key was overwritten")
	}
}

func TestLock(t *testing.T) {
	dir := t.TempDir()
	unlock, err := open(t, dir).Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := open(t, dir).Lock(); !errors.Is(err, ErrInUse) {
		t.Fatalf("got %v, want ErrInUse", err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if _, err := open(t, dir).Lock(); err != nil {
		t.Fatal(err)
	}
}

func TestTrust(t *testing.T) {
	a, b, c := open(t, t.TempDir()), open(t, t.TempDir()), open(t, t.TempDir())
	if a.Trusted(b.ID) {
		t.Fatal("trusted before being added")
	}
	if err := a.Trust(Peer{b.ID, "my laptop"}); err != nil {
		t.Fatal(err)
	}
	// Remove the final newline, as a text editor might.
	file := a.path(peersFile)
	data, _ := os.ReadFile(file)
	os.WriteFile(file, data[:len(data)-1], 0o600)
	if err := a.Trust(Peer{c.ID, ""}); err != nil {
		t.Fatal(err)
	}
	peers, err := a.Peers()
	if err != nil || len(peers) != 2 || peers[0].Name != "my laptop" || !a.Trusted(c.ID) {
		t.Fatalf("got %v, %v", peers, err)
	}
	if a.Trust(Peer{b.ID, "again"}) == nil || a.Trust(Peer{a.ID, "me"}) == nil {
		t.Fatal("accepted a duplicate or own key")
	}
	os.WriteFile(file, append(data, "rubbish\n"...), 0o600)
	if a.Trusted(b.ID) {
		t.Fatal("must refuse everyone when the file is damaged")
	}
}
