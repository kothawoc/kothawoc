package identity

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"errors"
	"math/big"
	"slices"

	"golang.org/x/crypto/nacl/box"
)

var prime = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(19))

// boxKey turns a device's key into the one of the same curve that is used for
// encryption (RFC 7748: u = (1+y)/(1-y)). It is public, so the time it takes tells
// nobody anything.
func (id ID) boxKey() (*[32]byte, error) {
	b := id
	b[31] &= 0x7f // the sign of x
	slices.Reverse(b[:])
	y := new(big.Int).SetBytes(b[:])
	below := new(big.Int).Sub(big.NewInt(1), y)
	below.Mod(below, prime)
	if y.Cmp(prime) >= 0 || below.Sign() == 0 {
		return nil, errors.New("unusable key")
	}
	u := new(big.Int).Add(big.NewInt(1), y)
	u.Mul(u, below.ModInverse(below, prime)).Mod(u, prime)
	var out [32]byte
	u.FillBytes(out[:])
	slices.Reverse(out[:])
	if k, err := ecdh.X25519().NewPublicKey(out[:]); err != nil || k == nil {
		return nil, errors.New("unusable key")
	}
	return &out, nil
}

// Seal encrypts something so that only the device can read it. It does not show
// who did that.
func (id ID) Seal(b []byte) ([]byte, error) {
	k, err := id.boxKey()
	if err != nil {
		return nil, err
	}
	return box.SealAnonymous(nil, b, k, rand.Reader)
}

// Unseal is the reverse of Seal, with the device's key.
func Unseal(key ed25519.PrivateKey, b []byte) ([]byte, error) {
	var id ID
	copy(id[:], key.Public().(ed25519.PublicKey))
	public, err := id.boxKey()
	if err != nil {
		return nil, err
	}
	h := sha512.Sum512(key.Seed())
	private := [32]byte(h[:32])
	out, ok := box.OpenAnonymous(nil, b, public, &private)
	if !ok {
		return nil, errors.New("not for this device, or damaged")
	}
	return out, nil
}
