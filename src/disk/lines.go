package disk

import (
	"crypto/rand"
	"encoding/base64"

	"golang.org/x/crypto/chacha20poly1305"
)

// Lines encrypts the lines of a file that only grows, which Sealed cannot do.
// The zero value leaves them as they are.
type Lines struct {
	Key []byte // 32 bytes, for nothing else
}

// Seal returns a line without a line break.
func (l Lines) Seal(b []byte) ([]byte, error) {
	if l.Key == nil {
		return b, nil
	}
	c, err := chacha20poly1305.NewX(l.Key)
	if err != nil {
		return nil, err
	}
	n := make([]byte, c.NonceSize(), c.NonceSize()+len(b)+c.Overhead())
	rand.Read(n)
	return base64.RawStdEncoding.AppendEncode(nil, c.Seal(n, n, b, nil)), nil
}

func (l Lines) Open(b []byte) ([]byte, error) {
	if l.Key == nil {
		return b, nil
	}
	c, err := chacha20poly1305.NewX(l.Key)
	if err != nil {
		return nil, err
	}
	b, err = base64.RawStdEncoding.AppendDecode(nil, b)
	if err != nil || len(b) < c.NonceSize() {
		return nil, ErrDamaged
	}
	if b, err = c.Open(nil, b[:c.NonceSize()], b[c.NonceSize():], nil); err != nil {
		return nil, ErrDamaged
	}
	return b, nil
}
