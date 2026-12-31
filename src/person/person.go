// Package person is about people, who may have several devices. A person is
// known by the public half of an identity key. With that key they sign which
// devices are theirs. It is used for nothing else.
package person

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"personalsync/identity"
)

// ID is a person's public key. It is a type of its own so that it cannot be
// taken for a device.
type ID identity.ID

// Of returns whom a key belongs to.
func Of(key ed25519.PrivateKey) (id ID) {
	copy(id[:], key.Public().(ed25519.PublicKey))
	return id
}

// String has 56 small letters and digits, the last few of which are a check. It
// is made like a Tor address, but is none.
func (id ID) String() string { return strings.TrimSuffix(identity.ID(id).Onion(), ".onion") }

// Parse is the reverse of String.
func Parse(s string) (ID, error) {
	id, err := identity.ParseOnion(strings.TrimSpace(s) + ".onion")
	if err != nil {
		return ID{}, errors.New("not a person's ID")
	}
	return ID(id), nil
}

func (id ID) MarshalText() ([]byte, error) { return []byte(id.String()), nil }

func (id *ID) UnmarshalText(b []byte) (err error) {
	*id, err = Parse(string(b))
	return err
}

// Statement says that a device belongs to a person, or no longer does. It is
// signed by that person.
type Statement struct {
	Person  ID
	Device  identity.ID
	Removed bool
	Time    time.Time
	sig     [ed25519.SignatureSize]byte
}

const (
	// intro starts everything that is signed here, so that a signature cannot be
	// used for anything else.
	intro   = "personalsync person statement v1\n"
	version = 1
	bodyLen = 1 + 1 + 8 + 2*ed25519.PublicKeySize
)

func (s Statement) body() []byte {
	b := []byte{version, 0}
	if s.Removed {
		b[1] = 1
	}
	b = binary.BigEndian.AppendUint64(b, uint64(s.Time.UnixNano()))
	return append(append(b, s.Person[:]...), s.Device[:]...)
}

// Sign makes a statement by the owner of key.
func Sign(key ed25519.PrivateKey, device identity.ID, removed bool, at time.Time) Statement {
	s := Statement{Person: Of(key), Device: device, Removed: removed, Time: time.Unix(0, at.UnixNano()).UTC()}
	copy(s.sig[:], ed25519.Sign(key, append([]byte(intro), s.body()...)))
	return s
}

// String is a single word that anyone can check with ParseStatement.
func (s Statement) String() string {
	return base64.RawURLEncoding.EncodeToString(append(s.body(), s.sig[:]...))
}

// ParseStatement also checks the signature. It accepts only what String makes,
// so that there is one way to write each.
func ParseStatement(text string) (s Statement, err error) {
	b, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil || len(b) != bodyLen+len(s.sig) || b[0] != version || b[1] > 1 {
		return s, errors.New("not a statement about a device")
	}
	s.Removed = b[1] == 1
	s.Time = time.Unix(0, int64(binary.BigEndian.Uint64(b[2:]))).UTC()
	copy(s.Person[:], b[10:])
	copy(s.Device[:], b[10+len(s.Person):])
	copy(s.sig[:], b[bodyLen:])
	if !ed25519.Verify(s.Person[:], append([]byte(intro), b[:bodyLen]...), s.sig[:]) {
		return Statement{}, errors.New("a statement about a device with a wrong signature")
	}
	return s, nil
}

// Newer says which of two statements about a device counts. A removal wins if
// they are equally old.
func (s Statement) Newer(old Statement) bool {
	if c := s.Time.Compare(old.Time); c != 0 {
		return c > 0
	}
	return s.Removed && !old.Removed
}

// NewKey makes an identity key.
func NewKey() (ed25519.PrivateKey, error) {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	return k, err
}

var letters = base32.StdEncoding.WithPadding(base32.NoPadding)

func check(seed []byte) []byte {
	h := sha256.Sum256(append([]byte("personalsync identity backup\n"), seed...))
	return h[:3]
}

// Code is a key in a form to print, with a check against typing mistakes.
func Code(key ed25519.PrivateKey) string {
	seed := key.Seed()
	s := letters.EncodeToString(append(bytes.Clone(seed), check(seed)...))
	var b strings.Builder
	for i, r := range s {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ParseCode is the reverse of Code. Spaces, small letters and the digits that
// look like letters do no harm.
func ParseCode(s string) (ed25519.PrivateKey, error) {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '0':
			return 'O'
		case r == '1':
			return 'I'
		case r == '8':
			return 'B'
		case r == '-' || r <= ' ':
			return -1
		}
		return r
	}, strings.ToUpper(s))
	b, err := letters.DecodeString(s)
	if err != nil || len(b) != ed25519.SeedSize+3 || !bytes.Equal(b[ed25519.SeedSize:], check(b[:ed25519.SeedSize])) {
		return nil, errors.New("that is not the whole backup code, or has a mistake in it")
	}
	return ed25519.NewKeyFromSeed(b[:ed25519.SeedSize]), nil
}
