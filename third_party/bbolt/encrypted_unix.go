//go:build !windows && !plan9

package bbolt

import (
	"crypto/aes"
	"crypto/cipher"
	"unsafe"

	"golang.org/x/sys/unix"
)

func newAES(key []byte) (cipher.Block, error) { return aes.NewCipher(key) }

// loadEncrypted takes the place of mmap. munmap works for both.
func (db *DB) loadEncrypted(sz int) error {
	b, err := unix.Mmap(-1, 0, sz, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		return err
	}
	st, err := db.file.Stat()
	if err == nil {
		size := min(int(st.Size()), sz)
		const part = 1 << 20
		for off := 0; off < size && err == nil; off += part {
			end := min(off+part, size)
			var n int
			if n, err = db.readFile(b[off:end], int64(off)); n == end-off {
				err = nil
			}
		}
	}
	if err != nil {
		_ = unix.Munmap(b)
		return err
	}
	db.dataref = b
	db.data = (*[maxMapSize]byte)(unsafe.Pointer(&b[0]))
	db.datasz = sz
	return nil
}
