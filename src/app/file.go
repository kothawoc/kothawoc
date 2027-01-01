package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/store"
)

// fileService takes a file that is not part of the synced ones. The request is
// a fileOffer, then the content follows. The answer is "ok", or why not.
const fileService = "file@personalsync.v1"

type fileOffer struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Transfer is a file on its way.
type Transfer struct {
	ID     int    `json:"id"`
	Device string `json:"device"` // its name
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Done   int64  `json:"done"`
	Out    bool   `json:"out"`
}

// moving keeps a Transfer in State while a file is copied.
type moving struct {
	a    *App
	t    Transfer
	told time.Time
}

func (a *App) move(t Transfer) *moving {
	a.mu.Lock()
	a.lastMove++
	t.ID = a.lastMove
	m := &moving{a: a, t: t}
	a.moving = append(a.moving, m)
	a.mu.Unlock()
	a.changed()
	return m
}

func (m *moving) Write(b []byte) (int, error) {
	m.a.mu.Lock()
	m.t.Done += int64(len(b))
	tell := time.Since(m.told) > 500*time.Millisecond
	if tell {
		m.told = time.Now()
	}
	m.a.mu.Unlock()
	if tell {
		m.a.changed()
	}
	return len(b), nil
}

func (m *moving) end() {
	m.a.mu.Lock()
	m.a.moving = slices.DeleteFunc(m.a.moving, func(x *moving) bool { return x == m })
	m.a.mu.Unlock()
	m.a.changed()
}

// SendFile gives a file to a device, which puts it with its downloads.
func (a *App) SendFile(id, name string, size int64, f io.Reader) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	to, _ := identity.ParseOnion(id)
	b, err := json.Marshal(fileOffer{name, size})
	if err != nil {
		return err
	}
	ch, err := a.node.Open(to, fileService, b)
	if errors.Is(err, link.ErrNotLinked) {
		return fmt.Errorf("%s is not connected", DeviceName(a.Profile, to))
	}
	if err != nil {
		return err
	}
	defer ch.Close()
	m := a.move(Transfer{Device: DeviceName(a.Profile, to), Name: name, Size: size, Out: true})
	defer m.end()
	// It answers early if it does not want the file.
	early := make(chan error, 1)
	go func() {
		b, err := io.ReadAll(io.LimitReader(ch, 500))
		if s := string(b); err == nil && s != "ok" {
			err = errors.New(cmp.Or(clean(s, 200, false), "the connection was lost"))
		}
		if err != nil {
			ch.Close()
		}
		early <- err
	}()
	in := &source{r: io.TeeReader(io.LimitReader(f, size), m)}
	n, err := io.Copy(ch, in)
	if in.err != nil { // the other device still waits for the rest
		return in.err
	}
	if err == nil && n != size {
		return errors.New("the file changed while it was sent")
	}
	if err == nil {
		err = ch.CloseWrite()
	}
	if err != nil {
		// The answer says why. It may even be good: once the other device has all, it
		// closes, perhaps before this one has said that this was all.
		select {
		case why := <-early:
			return why
		case <-time.After(5 * time.Second):
			return err
		}
	}
	return <-early
}

// source remembers a problem with reading, as io.Copy does not tell which side
// failed.
type source struct {
	r   io.Reader
	err error
}

func (s *source) Read(b []byte) (int, error) {
	n, err := s.r.Read(b)
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}

// SendPath sends a file of this device.
func (a *App) SendPath(id, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return err
	}
	if !i.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", filepath.Base(path))
	}
	return a.SendFile(id, filepath.Base(path), i.Size(), f)
}

func (a *App) sendPaths(id string, paths []string) error {
	var errs []error
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return errors.New("the whole path is needed")
		}
		if err := a.SendPath(id, p); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", filepath.Base(p), err))
		}
	}
	return errors.Join(errs...)
}

func (a *App) receiveFile(l *link.Link, ch link.Channel, extra []byte) {
	var o fileOffer
	refuse := func(why string) { fmt.Fprint(ch, why) }
	if json.Unmarshal(extra, &o) != nil || o.Size < 0 {
		refuse("not a file")
		return
	}
	if a.o.Inbox == "" {
		refuse("that device does not take files")
		return
	}
	if err := os.MkdirAll(a.o.Inbox, 0o755); err != nil {
		a.log.Warn("cannot receive a file", "err", err)
		refuse("that device has no place for files")
		return
	}
	free, err := freeSpace(a.o.Inbox)
	if a.o.Free != nil {
		free, err = a.o.Free()
	}
	if err == nil && o.Size > free-store.Reserve {
		refuse("that device does not have enough space")
		return
	}
	from, name := DeviceName(a.Profile, l.Peer), fileName(o.Name)
	m := a.move(Transfer{Device: from, Name: name, Size: o.Size})
	defer m.end()
	path, err := a.saveFile(ch, m, name, o.Size)
	if err != nil {
		a.log.Warn("a file was not received", "device", l.Peer.Fingerprint(), "err", err)
		refuse("it could not be saved there")
		return
	}
	if a.o.Received != nil {
		if err := a.o.Received(path); err != nil {
			a.log.Warn("a received file stays where it is", "err", err)
		}
	}
	fmt.Fprint(ch, "ok")
	a.log.Info("file received", "device", l.Peer.Fingerprint(), "size", o.Size)
	if a.o.Notify != nil {
		a.o.Notify(Note{From: from, Title: "Sent you a file", Text: filepath.Base(path) + "\nIt is with your downloads."})
	}
}

// saveFile shows a file under its name only when it is complete.
func (a *App) saveFile(r io.Reader, m io.Writer, name string, size int64) (_ string, err error) {
	f, err := os.CreateTemp(a.o.Inbox, ".personalsync-*.part")
	if err != nil {
		return "", err
	}
	defer func() {
		f.Close()
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	n, err := io.Copy(f, io.TeeReader(io.LimitReader(r, size), m))
	if err != nil {
		return "", err
	}
	if n != size {
		return "", io.ErrUnexpectedEOF
	}
	if err := errors.Join(f.Chmod(0o644), f.Close()); err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	for i := 1; ; i++ {
		path := filepath.Join(a.o.Inbox, name)
		if i > 1 {
			path = filepath.Join(a.o.Inbox, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext))
		}
		// Taking the name first, so that nothing is ever replaced.
		p, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, os.ErrExist) && i < 10000 {
			continue
		}
		if err != nil {
			return "", err
		}
		p.Close()
		if err := os.Rename(f.Name(), path); err != nil {
			os.Remove(path)
			return "", err
		}
		return path, nil
	}
}

// fileName makes a name from another device safe.
func fileName(s string) string {
	s = s[strings.LastIndexAny(s, `/\`)+1:]
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, clean(s, 1000, false))
	s = strings.Trim(s, ". ")
	ext := filepath.Ext(s)
	if len(ext) > 20 {
		ext = ""
	}
	base := strings.TrimSuffix(s, ext)
	for len(base)+len(ext) > 200 {
		_, n := utf8.DecodeLastRuneInString(base)
		base = base[:len(base)-n]
	}
	return cmp.Or(base, "file") + ext
}

// Downloads is the user's folder for them, or "".
func Downloads() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	// It answers with the home folder if there is none.
	if b, err := exec.Command("xdg-user-dir", "DOWNLOAD").Output(); err == nil {
		if p := strings.TrimSpace(string(b)); filepath.IsAbs(p) && filepath.Clean(p) != filepath.Clean(home) {
			return p
		}
	}
	return filepath.Join(home, "Downloads")
}
