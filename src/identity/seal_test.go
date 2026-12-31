package identity

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha512"
	"testing"
)

func TestSeal(t *testing.T) {
	for range 50 {
		_, key, _ := ed25519.GenerateKey(nil)
		var id ID
		copy(id[:], key.Public().(ed25519.PublicKey))
		// The converted halves have to belong together.
		h := sha512.Sum512(key.Seed())
		private, err := ecdh.X25519().NewPrivateKey(h[:32])
		if err != nil {
			t.Fatal(err)
		}
		if k, err := id.boxKey(); err != nil || !bytes.Equal(k[:], private.PublicKey().Bytes()) {
			t.Fatal("wrong key", err)
		}
		b, err := id.Seal([]byte("hello"))
		if err != nil {
			t.Fatal(err)
		}
		if out, err := Unseal(key, b); err != nil || string(out) != "hello" {
			t.Fatal(out, err)
		}
		b[len(b)-1] ^= 1
		if _, err := Unseal(key, b); err == nil {
			t.Error("changed")
		}
		_, other, _ := ed25519.GenerateKey(nil)
		b[len(b)-1] ^= 1
		if _, err := Unseal(other, b); err == nil {
			t.Error("another device can read it")
		}
	}
	for _, id := range []ID{{1}, {}} { // of small order
		if b, err := id.Seal([]byte("x")); err == nil && id == (ID{1}) {
			t.Error("sealed for nobody", b)
		}
	}
}
