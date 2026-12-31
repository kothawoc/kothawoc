package vault

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

// Memory is a key store for tests.
type memory map[string][]byte

func (m memory) Get(id string) ([]byte, error) {
	if k, ok := m[id]; ok {
		return k, nil
	}
	return nil, ErrNoKey
}
func (m memory) Set(id string, k []byte) error { m[id] = k; return nil }
func (m memory) Delete(id string) error        { delete(m, id); return nil }

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestUnlock(t *testing.T) {
	v, ks := New(), memory{}
	ok(t, v.UseKeyStore(ks))
	code, err := v.NewCode()
	ok(t, err)
	b, err := v.Marshal()
	ok(t, err)
	want, _ := v.Key("x", 32)
	check := func(ks KeyStore, code string) error {
		u, err := Unlock(b, ks, code)
		if err != nil {
			return err
		}
		if got, _ := u.Key("x", 32); !bytes.Equal(got, want) {
			t.Error("another key")
		}
		return nil
	}
	ok(t, check(ks, ""))
	ok(t, check(nil, code))
	ok(t, check(memory{}, code))
	typed := strings.NewReplacer("O", "0", "I", "1", "B", "8", "-", " ").Replace(strings.ToLower(code))
	ok(t, check(nil, " "+typed+"\n"))
	if err := check(nil, ""); !errors.Is(err, ErrLocked) {
		t.Error(err)
	}
	if err := check(memory{}, ""); !errors.Is(err, ErrLocked) || !errors.Is(err, ErrNoKey) {
		t.Error(err)
	}
	wrong, _ := New().NewCode()
	for _, c := range []string{wrong, "abc", code[1:]} {
		if err := check(nil, c); !errors.Is(err, ErrCode) {
			t.Error(c, err)
		}
	}
	if _, err := v.NewCode(); err != nil {
		t.Fatal(err)
	}
	b, _ = v.Marshal()
	if err := check(nil, code); !errors.Is(err, ErrCode) {
		t.Error("the old code works:", err)
	}
}

func TestSeal(t *testing.T) {
	v := New()
	b, err := v.Seal("a", []byte("secret"))
	ok(t, err)
	if !IsSealed(b) || bytes.Contains(b, []byte("secret")) {
		t.Fatalf("%s", b)
	}
	got, err := v.Open("a", b)
	if err != nil || string(got) != "secret" {
		t.Fatal(string(got), err)
	}
	if _, err := v.Open("b", b); err == nil {
		t.Error("opened under another name")
	}
	if _, err := New().Open("a", b); err == nil {
		t.Error("opened with another key")
	}
}

func TestSystem(t *testing.T) {
	keyring.MockInit()
	var s system
	if _, err := s.Get("a"); !errors.Is(err, ErrNoKey) {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nowhere") // not the user's
	key := bytes.Repeat([]byte{0, 255}, size/2)
	ok(t, s.Set("a", key))
	if k, err := s.Get("a"); err != nil || !bytes.Equal(k, key) {
		t.Fatal(k, err)
	}
	ok(t, keyring.Set(service, "a", ""))
	if _, err := s.Get("a"); !errors.Is(err, ErrNoKey) {
		t.Fatal(err)
	}
	ok(t, s.Delete("a"))
	ok(t, s.Delete("a"))
}
