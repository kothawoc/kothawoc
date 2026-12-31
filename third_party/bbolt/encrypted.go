package bbolt

import (
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/xts"
)

// This file is not part of bbolt. It was added for personalsync.

// EncryptionKey, if set, is called with the path of each database that is
// opened. If it returns a key, of 64 bytes, the file is encrypted with it, with
// AES-256 in XTS mode, as is usual for disks. All of the database is then kept
// in memory, as the file cannot be mapped. A wrong key gives ErrInvalid.
//
// XTS hides the content but does not show whether someone changed it.
var EncryptionKey func(path string) []byte

const sectorSize = 4096

type fileCipher struct{ c *xts.Cipher }

var errAlign = errors.New("access to an encrypted database is not aligned")

// each calls f for each sector that is not empty. Empty ones are parts of the
// file that were never written.
func (e *fileCipher) each(b []byte, off int64, f func(b []byte, sector uint64)) error {
	if len(b)%sectorSize != 0 || off%sectorSize != 0 {
		return errAlign
	}
	for i := 0; i < len(b); i += sectorSize {
		f(b[i:i+sectorSize], uint64(off+int64(i))/sectorSize)
	}
	return nil
}

func (db *DB) useEncryption(path string) error {
	if EncryptionKey == nil {
		return nil
	}
	key := EncryptionKey(path)
	if key == nil {
		return nil
	}
	c, err := xts.NewCipher(newAES, key)
	if err != nil {
		return err
	}
	db.cipher = &fileCipher{c}
	db.ops.writeAt = db.writeEncrypted
	return nil
}

func (db *DB) writeEncrypted(b []byte, off int64) (int, error) {
	out := make([]byte, len(b))
	err := db.cipher.each(b, off, func(p []byte, n uint64) {
		i := int(int64(n)*sectorSize - off)
		db.cipher.c.Encrypt(out[i:i+sectorSize], p, n)
	})
	if err != nil {
		return 0, err
	}
	n, err := db.file.WriteAt(out, off)
	if err == nil && db.dataref != nil {
		if off+int64(len(b)) > int64(len(db.dataref)) {
			return n, fmt.Errorf("write at %d is outside of the %d bytes in memory", off, len(db.dataref))
		}
		copy(db.dataref[off:], b)
	}
	return n, err
}

// readFile is db.file.ReadAt, also for encrypted files.
func (db *DB) readFile(b []byte, off int64) (int, error) {
	n, err := db.file.ReadAt(b, off)
	if db.cipher == nil {
		return n, err
	}
	if n%sectorSize != 0 && errors.Is(err, io.EOF) {
		n -= n % sectorSize // the end was cut off
	}
	if e := db.cipher.decrypt(b[:n], off); e != nil {
		return 0, e
	}
	return n, err
}

func (e *fileCipher) decrypt(b []byte, off int64) error {
	return e.each(b, off, func(p []byte, n uint64) {
		for _, c := range p {
			if c != 0 {
				e.c.Decrypt(p, p, n)
				return
			}
		}
	})
}
