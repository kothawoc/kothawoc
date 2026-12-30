package identity

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"testing"

	"golang.org/x/crypto/ssh"
)

func testKey() (ed25519.PrivateKey, ID) {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = 1
	k := ed25519.NewKeyFromSeed(seed)
	var id ID
	copy(id[:], k.Public().(ed25519.PublicKey))
	return k, id
}

func TestOnion(t *testing.T) {
	_, id := testKey()
	// Checked separately against go-arti's address code.
	const want = "z3gbkb64dxoxffmvdquqrchqsww3sbcndnz5nfxg34df22b32t6feiad.onion"
	if got := id.Onion(); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestSSHRoundTrip(t *testing.T) {
	_, id := testKey()
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(id.String()))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := FromSSH(k); err != nil || got != id {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestRejectsOtherKeyTypes(t *testing.T) {
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(ec.Public())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := FromSSH(k); err == nil {
		t.Fatal("accepted an ECDSA key")
	}
}
