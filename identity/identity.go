// Package identity handles device keys. A device is identified only by its
// ed25519 public key, which also determines its Tor onion address.
package identity

import (
	"crypto/ed25519"
	"crypto/sha3"
	"crypto/sha512"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"
)

// ID is a device's public key.
type ID [ed25519.PublicKeySize]byte

// FromSSH converts an SSH public key, refusing anything but ed25519.
func FromSSH(k ssh.PublicKey) (ID, error) {
	var id ID
	if k.Type() != ssh.KeyAlgoED25519 {
		return id, fmt.Errorf("unsupported key type %q: device keys are ed25519", k.Type())
	}
	ck, ok := k.(ssh.CryptoPublicKey)
	if !ok {
		return id, errors.New("unsupported key implementation")
	}
	pub, ok := ck.CryptoPublicKey().(ed25519.PublicKey)
	if !ok {
		return id, errors.New("not an ed25519 key")
	}
	copy(id[:], pub)
	return id, nil
}

// SSH returns the key in SSH form.
func (id ID) SSH() ssh.PublicKey {
	k, err := ssh.NewPublicKey(ed25519.PublicKey(id[:]))
	if err != nil {
		panic(err) // only possible for unsupported key types
	}
	return k
}

// String returns the key as an authorized_keys line without a comment.
func (id ID) String() string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(id.SSH())))
}

// Fingerprint is a short form for logs, in OpenSSH's SHA256 format.
func (id ID) Fingerprint() string { return ssh.FingerprintSHA256(id.SSH()) }

// Onion returns the device's v3 onion address, including ".onion".
func (id ID) Onion() string {
	const version = 3
	sum := sha3.Sum256(append(append([]byte(".onion checksum"), id[:]...), version))
	raw := append(append(append(make([]byte, 0, 35), id[:]...), sum[:2]...), version)
	return strings.ToLower(base32.StdEncoding.EncodeToString(raw)) + ".onion"
}

// ParseOnion is the reverse of Onion.
func ParseOnion(s string) (ID, error) {
	var id ID
	name, ok := strings.CutSuffix(strings.ToLower(s), ".onion")
	raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(name))
	if !ok || err != nil || len(raw) != len(id)+3 {
		return id, errors.New("not an onion address")
	}
	copy(id[:], raw)
	if id.Onion() != name+".onion" {
		return ID{}, errors.New("damaged onion address")
	}
	return id, nil
}

// TorKey expands a device key into the 64-byte form Tor uses for onion
// services. It has the same public half, so the onion address is ID.Onion.
func TorKey(k ed25519.PrivateKey) []byte {
	h := sha512.Sum512(k.Seed())
	h[0] &= 248
	h[31] &= 63
	h[31] |= 64
	return h[:]
}

// MarshalText encodes the ID compactly, for use in JSON.
func (id ID) MarshalText() ([]byte, error) {
	return []byte(base64.RawStdEncoding.EncodeToString(id[:])), nil
}

func (id *ID) UnmarshalText(b []byte) error {
	raw, err := base64.RawStdEncoding.Strict().DecodeString(string(b))
	if err != nil {
		return err
	}
	if len(raw) != len(id) {
		return errors.New("wrong device ID length")
	}
	copy(id[:], raw)
	return nil
}
