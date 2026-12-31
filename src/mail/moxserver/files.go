package moxserver

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mjl-/mox/store"
	"xmjl.nl/bstore"

	"personalsync/disk"
	"personalsync/mail"
)

// files are mox's message files. mox wants one for each message. Those of
// messages that are in the synced files are only links that name the content,
// so that each message is stored once. Others are new, and are here until the
// next sync.
type files struct {
	root   string  // the folder that disk is for
	disk   disk.FS // for messages that are not linked
	bodies mail.Bodies
	adding string // the content that mox is adding a message for; needs the account's lock
}

// The links lead nowhere by themselves. They are short enough for file systems
// to keep them in the directory's own structures, without using a block.
const linkPrefix = "synced:"

func linkTo(hash string) (string, error) {
	b, err := hex.DecodeString(hash)
	return linkPrefix + base64.RawURLEncoding.EncodeToString(b), err
}

// linked returns the hash that a message file names, or "" if it is a real file.
func linked(path string) string {
	to, err := os.Readlink(path)
	if err != nil || !strings.HasPrefix(to, linkPrefix) {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(to[len(linkPrefix):])
	if err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

func (f *files) name(path string) (string, error) {
	n, err := filepath.Rel(f.root, path)
	return filepath.ToSlash(n), err
}

func (f *files) Add(path string, src *os.File) error {
	if f.adding != "" {
		to, err := linkTo(f.adding)
		if err != nil {
			return err
		}
		return os.Symlink(to, path)
	}
	st, err := src.Stat()
	if err != nil {
		return err
	}
	return f.write(path, io.NewSectionReader(src, 0, st.Size()))
}

func (f *files) write(path string, src io.Reader) error {
	name, err := f.name(path)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(err, fs.ErrExist)
	}
	w, err := f.disk.Create(name)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, src)
	if err = errors.Join(err, w.Sync(), w.Close()); err != nil {
		os.Remove(path)
	}
	return err
}

func (f *files) Copy(dst, src string) error {
	if to, err := os.Readlink(src); err == nil {
		return os.Symlink(to, dst)
	}
	name, err := f.name(src)
	if err != nil {
		return err
	}
	r, err := f.disk.Open(name)
	if err != nil {
		return err
	}
	defer r.Close()
	return f.write(dst, r)
}

func (f *files) Open(path string) (store.MessageFile, error) {
	// A file can become a link in between.
	for range 2 {
		if h := linked(path); h != "" {
			return open(f.bodies(h))
		}
		name, err := f.name(path)
		if err != nil {
			return nil, err
		}
		if r, err := f.disk.Open(name); err == nil {
			return r, nil
		}
	}
	return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
}

// open avoids a nil file in a non-nil MessageFile.
func open(f disk.File, err error) (store.MessageFile, error) {
	if err != nil {
		return nil, err
	}
	return f, nil
}

// link replaces a message file, once the same content is in the synced files.
func (f *files) link(path, hash string, size int64) error {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return err // nil if it is a link
	}
	to, err := linkTo(hash)
	if err != nil {
		return err
	}
	body, err := f.bodies(hash)
	if err != nil {
		return err
	}
	defer body.Close()
	if st, err := body.Stat(); err != nil || st.Size() != size {
		return errors.Join(err, errors.New("the synced message has another size"))
	}
	tmp := path + ".link"
	os.Remove(tmp)
	if err := os.Symlink(to, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// linkAll does that for messages from before a crash, or from a version that
// kept two copies.
func (s *Server) linkAll() error {
	root := filepath.Join(s.acc.Dir, "msg")
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		id, err := strconv.ParseInt(d.Name(), 10, 64)
		if err != nil {
			return nil
		}
		l, m := personalsyncMessage{ID: id}, store.Message{ID: id}
		err = s.acc.DB.Read(context.Background(), func(t *bstore.Tx) error { return errors.Join(t.Get(&l), t.Get(&m)) })
		if err == nil {
			s.link(m, l.Synced)
		}
		return nil // it can stay as it is
	})
}

func (s *Server) link(m store.Message, synced string) {
	hash, err := mail.MessageOf(mail.Link{Synced: synced})
	if err != nil || len(m.MsgPrefix) > 0 || m.Expunged {
		return
	}
	if err := s.files.link(s.acc.MessagePath(m.ID), hash, m.Size); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log.Errorx("a message is stored twice", err)
	}
}

// UseBodies replaces Options.Bodies. It is for tests.
func (s *Server) UseBodies(b mail.Bodies) { s.files.bodies = b }
