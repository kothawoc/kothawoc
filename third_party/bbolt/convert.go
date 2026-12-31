package bbolt

import (
	"errors"
	"io"
	"os"

	"golang.org/x/crypto/xts"
)

// ConvertFile copies a database that is not open. The keys are as in
// EncryptionKey, and nil for a file that is not encrypted. Added for personalsync.
func ConvertFile(from, to string, fromKey, toKey []byte) (rerr error) {
	r, err := os.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { rerr = errors.Join(rerr, w.Sync(), w.Close()) }()
	cipher := func(key []byte) (*fileCipher, error) {
		if key == nil {
			return nil, nil
		}
		c, err := xts.NewCipher(newAES, key)
		return &fileCipher{c}, err
	}
	a, err1 := cipher(fromKey)
	b, err2 := cipher(toKey)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	buf, out := make([]byte, 1<<20), make([]byte, 1<<20)
	for off := int64(0); ; {
		n, err := io.ReadFull(r, buf)
		if n == 0 && err == io.EOF {
			return nil
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			return err
		}
		n = (n + sectorSize - 1) / sectorSize * sectorSize
		p := buf[:n]
		if a != nil {
			if err := a.decrypt(p, off); err != nil {
				return err
			}
		}
		if b != nil {
			err := b.each(p, off, func(s []byte, i uint64) {
				at := int64(i)*sectorSize - off
				for _, c := range s {
					if c != 0 {
						b.c.Encrypt(out[at:at+sectorSize], s, i)
						return
					}
				}
				clear(out[at : at+sectorSize])
			})
			if err != nil {
				return err
			}
			p = out[:n]
		}
		if _, err := w.Write(p); err != nil {
			return err
		}
		off += int64(n)
		clear(buf)
	}
}
