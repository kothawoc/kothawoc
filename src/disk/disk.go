// Package disk is the only way the store touches files. Everything above it
// deals in plain names and plain content, so storing files differently, such as
// encrypted, only needs another FS.
package disk

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"
)

// File is an open file.
type File interface {
	io.ReadWriteCloser
	io.ReaderAt
	// Stat gives the size of the content, however it is stored.
	Stat() (fs.FileInfo, error)
	Sync() error
}

// FS is one folder. Names are relative, use "/" and cannot lead outside it.
// Sizes are always those of the content.
type FS interface {
	Path() string // where the folder is, for messages
	// Real is where the system has a file or folder, such as for watching.
	Real(name string) string
	Open(name string) (File, error)
	// Create makes an empty file, or empties one, that only the user can read.
	// It is written from start to end, and nothing can be added after Sync.
	Create(name string) (File, error)
	// Continue opens a file whose writing was interrupted, to add the rest. What
	// is kept, which can be less than was written, is passed to seen.
	Continue(name string, seen io.Writer) (f File, kept int64, err error)
	ReadDir(name string) ([]fs.DirEntry, error)
	Lstat(name string) (fs.FileInfo, error)
	MkdirAll(name string) error
	Rename(from, to string) error // replaces to, all at once
	Remove(name string) error
	RemoveAll(name string) error
	SetTime(name string, t time.Time) error
	// SyncDir makes earlier changes to a directory's entries survive a power
	// cut, where the system can do that.
	SyncDir(name string) error
	Close() error
}

// Opener opens a folder that already exists.
type Opener func(path string) (FS, error)

// Plain stores files as they are.
func Plain(path string) (FS, error) {
	r, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	return plain{r}, nil
}

type plain struct{ root *os.Root }

func (p plain) Path() string { return p.root.Name() }

func (p plain) Real(name string) string { return filepath.Join(p.Path(), filepath.FromSlash(name)) }

func (p plain) open(name string, flags int) (File, error) {
	f, err := p.root.OpenFile(filepath.FromSlash(name), flags, 0o600)
	if err != nil {
		return nil, err // not a nil *os.File in a non-nil File
	}
	return f, nil
}

func (p plain) Open(name string) (File, error) { return p.open(name, os.O_RDONLY) }

func (p plain) Create(name string) (File, error) {
	return p.open(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC)
}

func (p plain) Continue(name string, seen io.Writer) (File, int64, error) {
	f, err := p.open(name, os.O_RDWR)
	if err != nil {
		return nil, 0, err
	}
	n, err := io.Copy(seen, f)
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, n, nil
}

func (p plain) ReadDir(name string) ([]fs.DirEntry, error) {
	d, err := p.root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.ReadDir(-1)
}

func (p plain) Lstat(name string) (fs.FileInfo, error) { return p.root.Lstat(filepath.FromSlash(name)) }
func (p plain) MkdirAll(name string) error {
	return p.root.MkdirAll(filepath.FromSlash(name), 0o700)
}
func (p plain) Rename(from, to string) error {
	return p.root.Rename(filepath.FromSlash(from), filepath.FromSlash(to))
}
func (p plain) Remove(name string) error    { return p.root.Remove(filepath.FromSlash(name)) }
func (p plain) RemoveAll(name string) error { return p.root.RemoveAll(filepath.FromSlash(name)) }
func (p plain) SetTime(name string, t time.Time) error {
	return p.root.Chtimes(filepath.FromSlash(name), t, t)
}

func (p plain) SyncDir(name string) error {
	d, err := p.root.Open(filepath.FromSlash(name))
	if err != nil {
		return err
	}
	defer d.Close()
	d.Sync() // not supported everywhere
	return nil
}

func (p plain) Close() error { return p.root.Close() }

// ReadFile reads a whole file.
func ReadFile(d FS, name string) ([]byte, error) {
	f, err := d.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// Put writes a file in one go. tmp is a folder for the unfinished file.
func Put(d FS, tmp, name string, b []byte) (err error) {
	if err := d.MkdirAll(path.Dir(name)); err != nil {
		return err
	}
	t := path.Join(tmp, "new-"+rand.Text())
	f, err := d.Create(t)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		err = d.Rename(t, name)
	}
	if err != nil {
		d.Remove(t)
	}
	return err
}
