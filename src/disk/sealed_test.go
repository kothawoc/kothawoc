package disk

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var key = bytes.Repeat([]byte{7}, 32)

func open(t *testing.T, s Sealed, dir string) FS {
	t.Helper()
	d, err := s.Open(dir)
	ok(t, err)
	t.Cleanup(func() { d.Close() })
	return d
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, d FS, name string, b []byte) {
	t.Helper()
	f, err := d.Create(name)
	ok(t, err)
	for rest := b; len(rest) > 0; { // in uneven parts
		n := min(len(rest), 1+rand.IntN(100000))
		_, err := f.Write(rest[:n])
		ok(t, err)
		rest = rest[n:]
	}
	ok(t, f.Sync())
	if _, sealed := f.(*sealedFile); !sealed {
		// can be longer
	} else if _, err := f.Write([]byte("x")); err == nil {
		t.Error("written after Sync")
	}
	ok(t, f.Close())
}

func noise(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rand.Uint32())
	}
	return b
}

func TestSealedContent(t *testing.T) {
	dir := t.TempDir()
	d := open(t, Sealed{Key: key}, dir)
	for _, n := range []int{0, 1, 100, pieceSize - 1, pieceSize, pieceSize + 1, 2 * pieceSize, 3*pieceSize + 17} {
		want := noise(n)
		write(t, d, "a file", want)
		got, err := ReadFile(d, "a file")
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%d bytes: got %d, %v", n, len(got), err)
		}
		i, err := d.Lstat("a file")
		ok(t, err)
		if i.Size() != int64(n) || i.Name() != "a file" {
			t.Errorf("%d bytes: %s has %d", n, i.Name(), i.Size())
		}
		f, err := d.Open("a file")
		ok(t, err)
		if i, _ := f.Stat(); i.Size() != int64(n) {
			t.Errorf("%d bytes: open file has %d", n, i.Size())
		}
		for range 50 { // anywhere, as with os.File
			off, b := rand.IntN(n+10), make([]byte, rand.IntN(n+10)+1)
			c, err := f.ReadAt(b, int64(off))
			w := want[min(off, n):min(off+len(b), n)]
			if !bytes.Equal(b[:c], w) || (c < len(b)) != errors.Is(err, io.EOF) {
				t.Fatalf("%d bytes at %d: got %d, want %d, %v", len(b), off, c, len(w), err)
			}
		}
		f.Close()

		stored, err := os.ReadFile(d.Real("a file"))
		ok(t, err)
		if n > 50 && bytes.Contains(stored, want[:32]) {
			t.Error("not encrypted")
		}
		// Any change shows.
		bad := func(what string, b []byte) {
			t.Helper()
			ok(t, os.WriteFile(d.Real("a file"), b, 0o600))
			if got, err := ReadFile(d, "a file"); !errors.Is(err, ErrDamaged) {
				t.Errorf("%d bytes, %s: read %d, %v", n, what, len(got), err)
			}
		}
		flipped := slices.Clone(stored)
		flipped[rand.IntN(len(flipped))] ^= 1
		bad("one bit changed", flipped)
		bad("cut", stored[:len(stored)-1])
		if n > pieceSize {
			bad("cut after a piece", stored[:headSize+pieceSize+tagSize])
			swapped := slices.Clone(stored)
			copy(swapped[headSize:], stored[headSize+100:headSize+200])
			bad("mixed up", swapped)
		}
		bad("longer", append(slices.Clone(stored), 0))
		bad("empty", nil)
	}
	write(t, d, "x", []byte("hello"))
	other := open(t, Sealed{Key: bytes.Repeat([]byte{8}, 32)}, dir)
	if list, err := other.ReadDir("."); len(list) > 0 || !errors.Is(err, ErrDamaged) {
		t.Error("another key:", list, err)
	}
}

func TestSealedNames(t *testing.T) {
	dir := t.TempDir()
	d := open(t, Sealed{Key: key}, dir)
	long := strings.Repeat("long name ", 25) // 250 bytes
	deep := "Fotos/" + long + "/" + long + "2.jpg"
	ok(t, d.MkdirAll(filepath.Dir(deep)))
	write(t, d, deep, []byte("one"))
	write(t, d, "Fotos/ünï 😀", []byte("two"))
	ok(t, d.Rename("Fotos/ünï 😀", "Fotos/"+long+"/b"))
	names := func(p string) (out []string) {
		t.Helper()
		list, err := d.ReadDir(p)
		ok(t, err)
		for _, e := range list {
			i, err := e.Info()
			ok(t, err)
			if i.Name() != e.Name() || !e.IsDir() && i.Size() != 3 {
				t.Error(i.Name(), e.Name(), i.Size())
			}
			out = append(out, e.Name())
		}
		slices.Sort(out)
		return out
	}
	if got := names("Fotos"); !slices.Equal(got, []string{long}) {
		t.Error(got)
	}
	if got := names("Fotos/" + long); !slices.Equal(got, []string{"b", long + "2.jpg"}) {
		t.Error(got)
	}
	filepath.WalkDir(dir, func(p string, e fs.DirEntry, _ error) error {
		if rel, _ := filepath.Rel(dir, p); strings.Contains(rel, "Fotos") || strings.Contains(rel, "long") || strings.Contains(rel, "jpg") {
			t.Error("name shows:", rel)
		}
		return nil
	})
	when := time.UnixMilli(1234567890123)
	ok(t, d.SetTime(deep, when))
	if i, err := d.Lstat(deep); err != nil || !i.ModTime().Equal(when) {
		t.Error(i, err)
	}
	if _, err := d.Open("Fotos/other"); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
	if err := d.Remove("Fotos"); err == nil {
		t.Error("removed a folder with files in it")
	}
	ok(t, d.Rename(deep, "Fotos/"+long+"/c"))
	ok(t, d.Remove("Fotos/"+long+"/b"))
	ok(t, d.Remove("Fotos/"+long+"/c"))
	ok(t, d.Remove("Fotos/"+long))
	ok(t, d.Remove("Fotos"))
	if list, _ := os.ReadDir(dir); len(list) > 0 {
		t.Error("left over:", list)
	}
}

func TestSealedOnly(t *testing.T) {
	dir := t.TempDir()
	ok(t, os.MkdirAll(filepath.Join(dir, "secret"), 0o700))
	ok(t, os.WriteFile(filepath.Join(dir, "secret/old"), []byte("before"), 0o600))
	d := open(t, Sealed{Key: key, Only: func(n string) bool { return strings.HasPrefix(n, "secret/") }}, dir)
	is := func(name, want string, plain bool) {
		t.Helper()
		b, err := ReadFile(d, name)
		if err != nil || string(b) != want {
			t.Errorf("%s: %q, %v", name, b, err)
		}
		if i, err := d.Lstat(name); err != nil || i.Size() != int64(len(want)) {
			t.Errorf("%s: size %v, %v", name, i, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, name)); (string(b) == want) != plain {
			t.Errorf("%s: readable: %v", name, !plain)
		}
	}
	is("secret/old", "before", true)
	write(t, d, "tmp", []byte("password"))
	is("tmp", "password", true)
	ok(t, d.Rename("tmp", "secret/new"))
	is("secret/new", "password", false)
	if _, err := d.Lstat("tmp"); err == nil {
		t.Error("the readable one is still there")
	}
	write(t, d, "secret/direct", []byte("password"))
	is("secret/direct", "password", false)
	ok(t, d.Rename("secret/old", "secret/old")) // how to encrypt what was there before
	is("secret/old", "before", false)
	write(t, d, "note", []byte("open"))
	is("note", "open", true)
	if err := (func() error { _, err := (Sealed{Key: []byte("short")}).Open(dir); return err })(); err == nil {
		t.Error("short key accepted")
	}
}

// A full disk or a crash can leave the small file with a long name half written.
func TestLongNameHalfWritten(t *testing.T) {
	dir, long := t.TempDir(), strings.Repeat("long ", 45)
	d := open(t, Sealed{Key: key}, dir)
	write(t, d, long, []byte("first"))
	names, err := filepath.Glob(filepath.Join(dir, "*"+nameFile))
	if err != nil || len(names) != 1 {
		t.Fatal(names, err)
	}
	ok(t, os.Truncate(names[0], 0))
	write(t, d, "other", nil)
	ok(t, d.Rename("other", long))
	list, err := d.ReadDir(".")
	if err != nil || len(list) != 1 || list[0].Name() != long {
		t.Errorf("%d files, %v", len(list), err)
	}
}
