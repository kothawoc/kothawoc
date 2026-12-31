//go:build windows || plan9

package bbolt

import (
	"crypto/cipher"
	"errors"
)

func newAES([]byte) (cipher.Block, error) {
	return nil, errors.New("encrypted databases are not supported on this system")
}

func (db *DB) loadEncrypted(int) error { return errors.New("not supported") }
