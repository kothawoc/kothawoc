package moxserver

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"go.etcd.io/bbolt"

	"personalsync/disk"
)

// useKey encrypts the databases below dir, or not if key is nil.
func useKey(dir string, key []byte) {
	bbolt.EncryptionKey = func(path string) []byte {
		if p, err := filepath.Rel(dir, path); err != nil || !filepath.IsLocal(p) {
			return nil
		}
		return key
	}
}

// Convert copies the folder of a server that is closed, encrypted differently.
// Mail programs do not notice that. The keys are as in Options.
func Convert(from, to string, fromDisk, toDisk disk.Opener, fromKey, toKey []byte) error {
	from, to = filepath.Join(from, "data"), filepath.Join(to, "data")
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	if _, err := os.Lstat(from); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	a, err := fromDisk(from)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := toDisk(to)
	if err != nil {
		return err
	}
	defer b.Close()
	return filepath.WalkDir(from, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, name)
		switch {
		case e.IsDir():
			if name == "tmp" {
				return fs.SkipDir
			}
			return os.MkdirAll(dst, 0o700)
		case e.Type() == fs.ModeSymlink:
			t, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(t, dst)
		case filepath.Ext(name) == ".db":
			return bbolt.ConvertFile(p, dst, fromKey, toKey)
		case !e.Type().IsRegular() || filepath.Base(filepath.Dir(filepath.Dir(name))) != "msg":
			return nil // of no importance
		}
		name = filepath.ToSlash(name)
		r, err := a.Open(name)
		if err != nil {
			return err
		}
		defer r.Close()
		w, err := b.Create(name)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, r)
		return errors.Join(err, w.Close())
	})
}
