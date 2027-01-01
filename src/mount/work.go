//go:build linux && !android

package mount

import (
	"crypto/aes"
	"crypto/rand"
	"io"
	"os"
	"sync"

	"golang.org/x/crypto/xts"
)

const sector = 4096

// work is a file while it is being changed. Programs write anywhere in it, which
// the encrypted files do not allow. It is on the disk without a name, encrypted
// with a key that only this has, and gone when it is closed.
type work struct {
	mu   sync.Mutex
	f    *os.File
	c    *xts.Cipher
	size int64
}

func newWork(dir string) (*work, error) {
	f, err := os.CreateTemp(dir, "work-")
	if err != nil {
		return nil, err
	}
	os.Remove(f.Name())
	key := make([]byte, 64)
	rand.Read(key)
	c, err := xts.NewCipher(aes.NewCipher, key)
	if err != nil {
		f.Close()
		return nil, err
	}
	return &work{f: f, c: c}, nil
}

// load reads sector n, which is empty where nothing was written.
func (w *work) load(b []byte, n int64) error {
	clear(b)
	if n*sector >= w.size {
		return nil
	}
	got, err := w.f.ReadAt(b, n*sector)
	if err == io.EOF && got == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	for _, x := range b {
		if x != 0 {
			w.c.Decrypt(b, b, uint64(n))
			return nil
		}
	}
	return nil // a hole
}

func (w *work) store(b []byte, n int64) error {
	out := make([]byte, sector)
	w.c.Encrypt(out, b, uint64(n))
	_, err := w.f.WriteAt(out, n*sector)
	return err
}

func (w *work) ReadAt(p []byte, off int64) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	b := make([]byte, sector)
	for n < len(p) && off < w.size {
		if err := w.load(b, off/sector); err != nil {
			return n, err
		}
		end := min(sector, w.size-off/sector*sector)
		k := copy(p[n:], b[off%sector:end])
		n, off = n+k, off+int64(k)
	}
	if n < len(p) {
		err = io.EOF
	}
	return n, err
}

func (w *work) WriteAt(p []byte, off int64) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	b := make([]byte, sector)
	for n < len(p) {
		at := off % sector
		if at != 0 || len(p)-n < sector {
			if err := w.load(b, off/sector); err != nil {
				return n, err
			}
		}
		k := copy(b[at:], p[n:])
		if err := w.store(b, off/sector); err != nil {
			return n, err
		}
		n, off = n+k, off+int64(k)
		w.size = max(w.size, off)
	}
	return n, nil
}

// Truncate also makes it longer.
func (w *work) Truncate(size int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if size < w.size {
		if at := size % sector; at != 0 {
			b := make([]byte, sector)
			if err := w.load(b, size/sector); err != nil {
				return err
			}
			clear(b[at:])
			if err := w.store(b, size/sector); err != nil {
				return err
			}
		}
		if err := w.f.Truncate((size + sector - 1) / sector * sector); err != nil {
			return err
		}
	}
	w.size = size
	return nil
}

func (w *work) Size() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.size
}

func (w *work) Close() error { return w.f.Close() }
