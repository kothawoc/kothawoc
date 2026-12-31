package store

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"personalsync/disk"
)

// scrambled stands in for an encrypting disk: what is stored differs from the
// content and is longer. Setting STORE_DISK=scrambled runs every test in this
// package on it.
type scrambled struct{ disk.FS }

const overhead = 16

type scrambledFile struct {
	disk.File
	read bool // past the header
}

type scrambledInfo struct{ fs.FileInfo }

func (i scrambledInfo) Size() int64 {
	if !i.Mode().IsRegular() {
		return i.FileInfo.Size()
	}
	return i.FileInfo.Size() - overhead
}

type scrambledEntry struct{ fs.DirEntry }

func (e scrambledEntry) Info() (fs.FileInfo, error) {
	i, err := e.DirEntry.Info()
	return scrambledInfo{i}, err
}

func flip(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[i] ^ 0xa5
	}
	return out
}

func (f *scrambledFile) Read(b []byte) (int, error) {
	if !f.read {
		f.read = true
		if _, err := f.File.Read(make([]byte, overhead)); err != nil {
			return 0, err
		}
	}
	n, err := f.File.Read(b)
	copy(b, flip(b[:n]))
	return n, err
}
func (f *scrambledFile) ReadAt(b []byte, off int64) (int, error) {
	n, err := f.File.ReadAt(b, off+overhead)
	copy(b, flip(b[:n]))
	return n, err
}
func (f *scrambledFile) Write(b []byte) (int, error) { return f.File.Write(flip(b)) }
func (f *scrambledFile) Stat() (fs.FileInfo, error) {
	i, err := f.File.Stat()
	return scrambledInfo{i}, err
}

func openScrambled(path string) (disk.FS, error) {
	d, err := disk.Plain(path)
	return scrambled{d}, err
}

func (s scrambled) Open(n string) (disk.File, error) {
	f, err := s.FS.Open(n)
	return &scrambledFile{File: f}, err
}
func (s scrambled) Create(n string) (disk.File, error) {
	f, err := s.FS.Create(n)
	if err == nil {
		_, err = f.Write(make([]byte, overhead))
	}
	return &scrambledFile{File: f}, err
}
func (s scrambled) Lstat(n string) (fs.FileInfo, error) {
	i, err := s.FS.Lstat(n)
	if err != nil {
		return nil, err
	}
	return scrambledInfo{i}, nil
}
func (s scrambled) ReadDir(n string) ([]fs.DirEntry, error) {
	list, err := s.FS.ReadDir(n)
	for i := range list {
		list[i] = scrambledEntry{list[i]}
	}
	return list, err
}

var testDisk disk.Opener = disk.Plain

func TestMain(m *testing.M) {
	if os.Getenv("STORE_DISK") == "scrambled" {
		testDisk = openScrambled
	}
	os.Exit(m.Run())
}

func onScrambled() bool { return os.Getenv("STORE_DISK") == "scrambled" }

// writeRaw and readRaw act as another program using the same kind of disk.
func writeRaw(p, content string) error {
	b := []byte(content)
	if onScrambled() {
		b = append(make([]byte, overhead), flip(b)...)
	}
	return os.WriteFile(p, b, 0o600)
}

func readRaw(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err == nil && onScrambled() {
		b = flip(b[overhead:])
	}
	return string(b), err
}

// Nothing may get round the disk layer and leave content readable.
func TestNothingBypassesDisk(t *testing.T) {
	old := os.Getenv("STORE_DISK")
	os.Setenv("STORE_DISK", "scrambled")
	defer os.Setenv("STORE_DISK", old)
	a, b := newDev(t, 1), newDev(t, 2)
	for _, d := range []*dev{a, b} {
		d.Close()
		d.profile = t.TempDir()
		d.disk = openScrambled
	}
	a.open(1)
	b.open(2)
	a.edit("private-name.txt", "private content")
	settleAll(t, a, b)
	a.edit("private-name.txt", "private content A")
	b.edit("private-name.txt", "private content B")
	settleAll(t, a, b)
	if got := same(t, a, b); len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	for _, d := range []*dev{a, b} {
		filepath.WalkDir(d.profile, func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() {
				if raw, _ := os.ReadFile(p); bytes.Contains(raw, []byte("private")) {
					t.Errorf("%s is readable", p)
				}
			}
			return err
		})
	}
}
