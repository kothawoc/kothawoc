package app

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"personalsync/disk"
	"personalsync/mail/moxserver"
	"personalsync/news"
	"personalsync/profile"
	"personalsync/store"
)

// CanConvert checks that Convert can work, and that the files can be read
// afterwards.
func CanConvert(p *profile.Profile, on bool) error {
	from, have := p.Storage(), p.Protection()
	if on && !have.KeyStore && !p.CodeGiven() {
		return errNoStore
	}
	if on && !have.Code {
		return errors.New("make a recovery code first. Without it, everything is lost if the key store is")
	}
	var need int64
	for _, d := range []string{filepath.Join(p.Dir, from.Folder), filepath.Join(p.Dir, from.Index), filepath.Join(p.Dir, from.Groups), filepath.Join(p.State, from.Mail)} {
		filepath.WalkDir(d, func(_ string, e fs.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() {
				if i, err := e.Info(); err == nil {
					need += i.Size() + 4096
				}
			}
			return nil
		})
	}
	need += need/20 + 50<<20
	if free, err := freeSpace(p.Dir); err == nil && free < need {
		return fmt.Errorf("not enough space: %d MB are needed for a while, and %d MB are free", need>>20, free>>20)
	}
	return nil
}

// Convert copies everything to the other kind of storage, checks the copy, and
// only then deletes the original. If anything goes wrong nothing has changed. The
// program must not be running.
func Convert(p *profile.Profile, on bool) (err error) {
	from, to := p.Storage(), p.StorageFor(on)
	if from.Encrypted == on {
		return nil
	}
	what := map[bool]string{true: "encrypting", false: "decrypting"}[on]
	dirs := func(s profile.Storage) (folder, index, mail string) {
		return filepath.Join(p.Dir, s.Folder), filepath.Join(p.Dir, s.Index), filepath.Join(p.State, s.Mail)
	}
	folder, index, mail := dirs(from)
	newFolder, newIndex, newMail := dirs(to)
	groups, newGroups := filepath.Join(p.Dir, from.Groups), filepath.Join(p.Dir, to.Groups)
	// From a try that was interrupted. Something else of that name is kept.
	mark := filepath.Join(p.Dir, "converting")
	_, tried := os.Lstat(mark)
	for _, d := range []string{newFolder, newIndex, newMail, newGroups} {
		if _, err := os.Lstat(d); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if tried != nil {
			return fmt.Errorf("%s: %s is in the way", what, d)
		}
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w. Nothing was changed", what, err)
			for _, d := range []string{newFolder, newIndex, newMail, newGroups} {
				os.RemoveAll(d)
			}
		}
		os.Remove(mark)
	}()

	if _, err := os.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(index); errors.Is(err, fs.ErrNotExist) {
			return p.SetStorage(on) // a new profile, which has nothing yet
		}
	}
	if err := convertFolder(folder, newFolder, from.Disk, to.Disk, nil); err != nil {
		return err
	}
	if err := convertFolder(index, newIndex, from.IndexDisk, to.IndexDisk, store.IsIndex); err != nil {
		return err
	}
	a, err1 := from.Lines()
	b, err2 := to.Lines()
	if err := errors.Join(err1, err2, store.ConvertIndex(index, newIndex, a, b)); err != nil {
		return err
	}
	if _, err := os.Lstat(groups); err == nil {
		if err := convertFolder(groups, newGroups, from.IndexDisk, to.IndexDisk, news.IsIndex); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(mail); err == nil {
		k1, err1 := from.MailKey()
		k2, err2 := to.MailKey()
		if err := errors.Join(err1, err2, moxserver.Convert(mail, newMail, from.MailDisk, to.MailDisk, k1, k2)); err != nil {
			return err
		}
	}
	syncAll()
	return p.SetStorage(on)
}

func convertFolder(from, to string, openFrom, openTo disk.Opener, skip func(string) bool) error {
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	a, err := openFrom(from)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := openTo(to)
	if err != nil {
		return err
	}
	defer b.Close()
	return copyFolder(a, b, ".", skip)
}

func copyFolder(from, to disk.FS, dir string, skip func(string) bool) error {
	list, err := from.ReadDir(dir)
	if err != nil && skip == nil { // otherwise names that are not encrypted are expected
		return err
	}
	for _, e := range list {
		p := path.Join(dir, e.Name())
		if skip != nil && skip(p) {
			continue
		}
		switch {
		case p == store.Unfinished: // cannot always be read, and is fetched again
		case e.IsDir():
			if err := to.MkdirAll(p); err != nil {
				return err
			}
			err = copyFolder(from, to, p, skip)
		case e.Type().IsRegular():
			err = copyFile(from, to, p)
		default:
			err = fmt.Errorf("%s is not an ordinary file. Move it away first", from.Real(p))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func copyFile(from, to disk.FS, p string) error {
	r, err := from.Open(p)
	if err != nil {
		return err
	}
	defer r.Close()
	st, err := r.Stat()
	if err != nil {
		return err
	}
	w, err := to.Create(p)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), r)
	if err = errors.Join(err, w.Close()); err != nil {
		return err
	}
	if n != st.Size() {
		return fmt.Errorf("%s changed meanwhile", p)
	}
	c, err := to.Open(p)
	if err != nil {
		return err
	}
	defer c.Close()
	check := sha256.New()
	if _, err := io.Copy(check, c); err != nil {
		return err
	}
	if !bytes.Equal(check.Sum(nil), h.Sum(nil)) {
		return fmt.Errorf("%s: the copy differs", p)
	}
	return to.SetTime(p, st.ModTime())
}
