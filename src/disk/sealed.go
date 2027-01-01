package disk

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// Sealed encrypts files, on top of Plain.
//
// A file is a header and then pieces of 64 KiB, each with ChaCha20-Poly1305. The
// header has a random number, which with the key makes a key for that file only.
// So numbering the pieces is enough to never use a nonce twice. The last piece
// is marked, which shows if a file was cut short.
//
// Names are encrypted one by one, always with the same result, so that a file can be found.
// Someone without the key sees how many files there are, their sizes and times,
// and which folders have files of the same name.
type Sealed struct {
	// Key has 32 bytes.
	Key []byte
	// Only, if set, picks the files to encrypt. Others, and all names, stay as they are.
	Only func(name string) bool
}

const (
	magic     = "\x00psync1\n"
	idSize    = 24
	headSize  = len(magic) + idSize
	pieceSize = 64 << 10
	tagSize   = chacha20poly1305.Overhead
	longest   = 255 // bytes in a file name, on most systems
)

// ErrDamaged means that a file was changed or cut short, or that the key is
// another one.
var ErrDamaged = errors.New("cannot decrypt: damaged, or encrypted with another key")

// Open is an Opener.
func (s Sealed) Open(path string) (FS, error) {
	if len(s.Key) != 32 {
		return nil, errors.New("the key for files must have 32 bytes")
	}
	p, err := Plain(path)
	if err != nil {
		return nil, err
	}
	f := sealed{FS: p, key: s.Key, only: s.Only}
	if f.macKey, err = Derive(s.Key, nil, "names mac", 32); err == nil {
		var k []byte
		if k, err = Derive(s.Key, nil, "names", 32); err == nil {
			f.names, err = aes.NewCipher(k)
		}
	}
	if err != nil {
		p.Close()
		return nil, err
	}
	return f, nil
}

// Derive makes a key for one purpose.
func Derive(key, salt []byte, purpose string, size int) ([]byte, error) {
	return hkdf.Key(sha256.New, key, salt, "personalsync "+purpose, size)
}

type sealed struct {
	FS
	key    []byte
	macKey []byte
	names  cipher.Block
	only   func(string) bool
}

// Names.

func (s sealed) keystream(iv, b []byte) []byte {
	out := make([]byte, len(b))
	cipher.NewCTR(s.names, iv).XORKeyStream(out, b)
	return out
}

func (s sealed) mac(name string) []byte {
	m := hmac.New(sha256.New, s.macKey)
	m.Write([]byte(name))
	return m.Sum(nil)[:aes.BlockSize]
}

// hide encrypts one name. The first part depends on the name, and so also
// shows later whether it was changed.
func (s sealed) hide(name string) string {
	iv := s.mac(name)
	return base64.RawURLEncoding.EncodeToString(append(iv, s.keystream(iv, []byte(name))...))
}

func (s sealed) show(hidden string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(hidden)
	if err != nil || len(b) < aes.BlockSize {
		return "", ErrDamaged
	}
	name := string(s.keystream(b[:aes.BlockSize], b[aes.BlockSize:]))
	if !hmac.Equal(s.mac(name), b[:aes.BlockSize]) {
		return "", ErrDamaged
	}
	return name, nil
}

// An encrypted name is longer. If it gets too long, the file has a short name
// made from it, and the full one is in a small file next to it.
const (
	short    = "~"
	nameFile = ".name"
)

func shorten(hidden string) string {
	h := sha256.Sum256([]byte(hidden))
	return short + base64.RawURLEncoding.EncodeToString(h[:])
}

// at translates a path. long has the full name if the last part was shortened.
func (s sealed) at(name string) (p, long string) {
	if s.only != nil || name == "." || name == "" {
		return name, ""
	}
	parts := strings.Split(path.Clean(name), "/")
	for i, n := range parts {
		long = ""
		if parts[i] = s.hide(n); len(parts[i]) > longest {
			long = parts[i]
			parts[i] = shorten(long)
		}
	}
	return path.Join(parts...), long
}

// place is at, for something that is about to be made there.
func (s sealed) place(name string) (string, error) {
	p, long := s.at(name)
	if long == "" {
		return p, nil
	}
	// A crash or a full disk may have left only a part of it.
	if b, err := ReadFile(s.FS, p+nameFile); err == nil && string(b) == long {
		return p, nil
	}
	f, err := s.FS.Create(p + nameFile)
	if err != nil {
		return p, err
	}
	_, err = f.Write([]byte(long))
	return p, errors.Join(err, f.Sync(), f.Close())
}

// gone cleans up after something was removed.
func (s sealed) gone(p, long string) {
	if long != "" {
		if _, err := s.FS.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			s.FS.Remove(p + nameFile)
		}
	}
}

func (s sealed) Real(name string) string {
	p, _ := s.at(name)
	return s.FS.Real(p)
}

// Content.

func plainSize(stored int64) int64 {
	body := stored - int64(headSize)
	if body < int64(tagSize) {
		return 0
	}
	pieces := (body + pieceSize + int64(tagSize) - 1) / (pieceSize + int64(tagSize))
	return max(body-pieces*int64(tagSize), 0)
}

type info struct {
	fs.FileInfo
	name string
	size int64
}

func (i info) Name() string { return i.name }
func (i info) Size() int64  { return i.size }

func (s sealed) info(name, p string, i fs.FileInfo) fs.FileInfo {
	size := i.Size()
	if i.Mode().IsRegular() && s.isSealed(name, p) {
		size = plainSize(size)
	}
	return info{i, path.Base(name), size}
}

// isSealed says whether a file is encrypted. With Only, some may still be as
// they were before.
func (s sealed) isSealed(name, p string) bool {
	if s.only == nil {
		return true
	}
	if !s.only(name) {
		return false
	}
	f, err := s.FS.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	return hasMagic(f)
}

func hasMagic(f io.ReaderAt) bool {
	b := make([]byte, len(magic))
	n, _ := f.ReadAt(b, 0)
	return string(b[:n]) == magic
}

type sealedFile struct {
	File
	name  string
	aead  cipher.AEAD
	size  int64 // of the content, when reading
	write bool

	mu    sync.Mutex
	pos   int64
	buf   []byte // the piece being written, or the one read last
	piece int64  // its number; when reading, -1 if there is none
	done  bool   // the last piece is written
	err   error
}

func (s sealed) aead(id []byte) (cipher.AEAD, error) {
	k, err := Derive(s.key, id, "file", chacha20poly1305.KeySize)
	if err != nil {
		return nil, err
	}
	return chacha20poly1305.New(k)
}

func nonce(piece int64, last bool) []byte {
	n := make([]byte, chacha20poly1305.NonceSize)
	binary.BigEndian.PutUint64(n[3:], uint64(piece))
	if last {
		n[11] = 1
	}
	return n
}

func (s sealed) Open(name string) (File, error) {
	p, _ := s.at(name)
	f, err := s.FS.Open(p)
	if err != nil {
		return nil, err
	}
	if s.only != nil && (!s.only(name) || !hasMagic(f)) {
		return f, nil
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	out := &sealedFile{File: f, name: name, piece: -1}
	if !st.Mode().IsRegular() {
		out.err = &fs.PathError{Op: "read", Path: name, Err: errors.New("not an ordinary file")}
		return out, nil
	}
	head := make([]byte, headSize)
	if n, err := f.ReadAt(head, 0); n < headSize || !bytes.HasPrefix(head, []byte(magic)) || st.Size() < int64(headSize+tagSize) {
		f.Close()
		if err == nil || errors.Is(err, io.EOF) {
			err = ErrDamaged
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	out.size = plainSize(st.Size())
	if out.aead, err = s.aead(head[len(magic):]); err != nil {
		f.Close()
		return nil, err
	}
	return out, nil
}

func (s sealed) Create(name string) (File, error) {
	if s.only != nil && !s.only(name) {
		return s.FS.Create(name)
	}
	p, err := s.place(name)
	if err != nil {
		return nil, err
	}
	f, err := s.FS.Create(p)
	if err != nil {
		return nil, err
	}
	head := make([]byte, headSize)
	copy(head, magic)
	rand.Read(head[len(magic):])
	out := &sealedFile{File: f, name: name, write: true, buf: make([]byte, 0, pieceSize)}
	if out.aead, err = s.aead(head[len(magic):]); err == nil {
		_, err = f.Write(head)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return out, nil
}

// Continue keeps the whole pieces that can be read, but not one marked as the
// last, as others follow it now. A piece that was cut off is written again
// with the same nonce. That is safe if its content is the same, so only
// continue with the rest of the same file.
func (s sealed) Continue(name string, seen io.Writer) (_ File, kept int64, err error) {
	p, _ := s.at(name)
	f, err := s.FS.(plain).open(p, os.O_RDWR)
	if err != nil {
		return nil, 0, err
	}
	defer func() {
		if err != nil {
			f.Close()
		}
	}()
	if s.only != nil && !s.only(name) {
		kept, err = io.Copy(seen, f)
		return f, kept, err
	}
	head := make([]byte, headSize)
	if _, err := io.ReadFull(f, head); err != nil || !bytes.HasPrefix(head, []byte(magic)) {
		return nil, 0, fmt.Errorf("%s: %w", name, ErrDamaged)
	}
	out := &sealedFile{File: f, name: name, write: true, buf: make([]byte, 0, pieceSize)}
	if out.aead, err = s.aead(head[len(magic):]); err != nil {
		return nil, 0, err
	}
	c := make([]byte, pieceSize+tagSize)
	for {
		if _, err := io.ReadFull(f, c); err != nil {
			break
		}
		b, err := out.aead.Open(c[:0], nonce(out.piece, false), c, nil)
		if err != nil {
			break
		}
		if _, err := seen.Write(b); err != nil {
			return nil, 0, err
		}
		out.piece++
	}
	out.pos = out.piece * pieceSize
	end := int64(headSize) + out.piece*(pieceSize+int64(tagSize))
	real := f.(*os.File)
	if err := real.Truncate(end); err != nil {
		return nil, 0, err
	}
	if _, err := real.Seek(end, io.SeekStart); err != nil {
		return nil, 0, err
	}
	return out, out.pos, nil
}

func (f *sealedFile) flush(last bool) {
	if f.err != nil {
		return
	}
	_, f.err = f.File.Write(f.aead.Seal(nil, nonce(f.piece, last), f.buf, nil))
	f.piece++
	f.buf = f.buf[:0]
	f.done = last
}

func (f *sealedFile) Write(b []byte) (n int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.write || f.done {
		return 0, &fs.PathError{Op: "write", Path: f.name, Err: errors.New("the file is complete")}
	}
	for len(b) > 0 && f.err == nil {
		if len(f.buf) == pieceSize { // only now is it known not to be the last
			f.flush(false)
		}
		c := min(len(b), pieceSize-len(f.buf))
		f.buf = append(f.buf, b[:c]...)
		b, n = b[c:], n+c
		f.pos += int64(c)
	}
	return n, f.err
}

func (f *sealedFile) finish() error {
	if f.write && !f.done {
		f.flush(true)
	}
	if f.write {
		return f.err
	}
	return nil
}

// Sync also ends the file: nothing can be written after it.
func (f *sealedFile) Sync() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return errors.Join(f.finish(), f.File.Sync())
}

func (f *sealedFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return errors.Join(f.finish(), f.File.Close())
}

func (f *sealedFile) Stat() (fs.FileInfo, error) {
	i, err := f.File.Stat()
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case !i.Mode().IsRegular():
		return info{i, path.Base(f.name), i.Size()}, nil
	case f.write:
		return info{i, path.Base(f.name), f.pos}, nil
	}
	return info{i, path.Base(f.name), plainSize(i.Size())}, nil
}

func (f *sealedFile) Read(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.readAt(b, f.pos)
	f.pos += int64(n)
	if n > 0 {
		err = nil
	}
	return n, err
}

func (f *sealedFile) ReadAt(b []byte, off int64) (n int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for n < len(b) {
		c, err := f.readAt(b[n:], off+int64(n))
		n += c
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// readAt reads from one piece.
func (f *sealedFile) readAt(b []byte, off int64) (int, error) {
	switch {
	case f.err != nil:
		return 0, f.err
	case f.write:
		return 0, &fs.PathError{Op: "read", Path: f.name, Err: errors.New("the file is being written")}
	case off < 0:
		return 0, &fs.PathError{Op: "read", Path: f.name, Err: fs.ErrInvalid}
	case len(b) == 0:
		return 0, nil
	case off >= f.size && f.size > 0:
		return 0, io.EOF
	}
	last := max(f.size-1, 0) / pieceSize
	if i := off / pieceSize; i != f.piece || f.size == 0 {
		i = min(i, last)
		c := make([]byte, min(f.size-i*pieceSize, pieceSize)+int64(tagSize))
		n, err := f.File.ReadAt(c, int64(headSize)+i*(pieceSize+int64(tagSize)))
		if n < len(c) {
			if err == nil || errors.Is(err, io.EOF) {
				err = ErrDamaged
			}
			return 0, fmt.Errorf("%s: %w", f.name, err)
		}
		if f.buf, err = f.aead.Open(c[:0], nonce(i, i == last), c, nil); err != nil {
			f.piece = -1
			return 0, fmt.Errorf("%s: %w", f.name, ErrDamaged)
		}
		f.piece = i
	}
	n := 0
	if start := off - f.piece*pieceSize; start < int64(len(f.buf)) {
		n = copy(b, f.buf[start:])
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

// The rest of FS.

type entry struct {
	fs.DirEntry
	name string
	info func() (fs.FileInfo, error)
}

func (e entry) Name() string               { return e.name }
func (e entry) Info() (fs.FileInfo, error) { return e.info() }

func (s sealed) ReadDir(name string) ([]fs.DirEntry, error) {
	p, _ := s.at(name)
	list, err := s.FS.ReadDir(p)
	out := make([]fs.DirEntry, 0, len(list))
	for _, d := range list {
		stored, clear := d.Name(), d.Name()
		if s.only == nil {
			if strings.HasSuffix(stored, nameFile) {
				continue
			}
			hidden := stored
			if strings.HasPrefix(stored, short) {
				b, e := ReadFile(s.FS, path.Join(p, stored+nameFile))
				if e != nil || shorten(string(b)) != stored {
					err = errors.Join(err, fmt.Errorf("%s: name of %s: %w", name, stored, ErrDamaged))
					continue
				}
				hidden = string(b)
			}
			var e error
			if clear, e = s.show(hidden); e != nil {
				err = errors.Join(err, fmt.Errorf("%s: name %q: %w", name, stored, e))
				continue
			}
		}
		out = append(out, entry{d, clear, func() (fs.FileInfo, error) {
			i, err := d.Info()
			if err != nil {
				return nil, err
			}
			return s.info(path.Join(name, clear), path.Join(p, stored), i), nil
		}})
	}
	return out, err
}

func (s sealed) Lstat(name string) (fs.FileInfo, error) {
	p, _ := s.at(name)
	i, err := s.FS.Lstat(p)
	if err != nil {
		return nil, err
	}
	return s.info(name, p, i), nil
}

func (s sealed) MkdirAll(name string) error {
	if s.only != nil {
		return s.FS.MkdirAll(name)
	}
	for i, c := range name + "/" {
		if c == '/' && i > 0 {
			p, err := s.place(name[:i])
			if err != nil {
				return err
			}
			if err := s.FS.MkdirAll(p); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s sealed) Rename(from, to string) error {
	if s.only != nil && s.only(to) && !s.isSealed(from, from) {
		return s.convert(from, to)
	}
	a, long := s.at(from)
	b, err := s.place(to)
	if err != nil {
		return err
	}
	if err := s.FS.Rename(a, b); err != nil {
		return err
	}
	s.gone(a, long)
	return nil
}

// convert is for a file that was not encrypted, as its name was another one.
func (s sealed) convert(from, to string) error {
	r, err := s.FS.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	st, err := r.Stat()
	if err != nil {
		return err
	}
	if hasMagic(r) {
		return s.FS.Rename(from, to)
	}
	tmp := from + ".sealed"
	always := s
	always.only = func(string) bool { return true }
	w, err := always.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	if err = errors.Join(err, w.Sync(), w.Close()); err == nil {
		if err = s.FS.SetTime(tmp, st.ModTime()); err == nil {
			err = s.FS.Rename(tmp, to)
		}
	}
	if err != nil {
		s.FS.Remove(tmp)
		return err
	}
	if path.Clean(from) == path.Clean(to) {
		return nil
	}
	return s.FS.Remove(from)
}

func (s sealed) Remove(name string) error {
	p, long := s.at(name)
	err := s.FS.Remove(p)
	if err != nil && s.only == nil && s.onlyNames(p) {
		err = s.FS.Remove(p)
	}
	if err == nil {
		s.gone(p, long)
	}
	return err
}

// onlyNames deletes the long names that a crash left in a folder, if it has
// nothing else.
func (s sealed) onlyNames(p string) bool {
	list, err := s.FS.ReadDir(p)
	if err != nil || len(list) == 0 {
		return false
	}
	for _, d := range list {
		if !strings.HasSuffix(d.Name(), nameFile) {
			return false
		}
	}
	for _, d := range list {
		s.FS.Remove(path.Join(p, d.Name()))
	}
	return true
}

func (s sealed) RemoveAll(name string) error {
	p, long := s.at(name)
	err := s.FS.RemoveAll(p)
	if err == nil {
		s.gone(p, long)
	}
	return err
}

func (s sealed) SetTime(name string, t time.Time) error {
	p, _ := s.at(name)
	return s.FS.SetTime(p, t)
}

func (s sealed) SyncDir(name string) error {
	p, _ := s.at(name)
	return s.FS.SyncDir(p)
}
