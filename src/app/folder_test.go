package app

import (
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"personalsync/disk"
	"personalsync/profile"
)

type shownFolder struct {
	d      disk.FS
	at     string
	closed bool
}

func (s *shownFolder) Close() error {
	_, err := s.d.Lstat(".") // must still be there, to save the last changes
	s.closed = err == nil
	return err
}

func TestOrdinaryFolder(t *testing.T) {
	p, err := profile.OpenWith(profile.At(t.TempDir()), profile.Keys{Store: memory{}})
	ok(t, err)
	var got *shownFolder
	var problem error
	o := Options{Mount: func(d disk.FS, at string, _ *slog.Logger) (io.Closer, error) {
		if problem != nil {
			return nil, problem
		}
		got = &shownFolder{d: d, at: at}
		return got, nil
	}}
	start := func() *App {
		t.Helper()
		a, err := Start(p, o)
		ok(t, err)
		return a
	}
	place := func(a *App) Service {
		for _, s := range (&dev{t: t, App: a}).state().Services {
			if s.Name == "folder" {
				return s
			}
		}
		return Service{}
	}
	a := start()
	if a.on("folder") {
		t.Error("on without being asked for")
	}
	ok(t, a.SetFeature("folder", true))
	if got != nil {
		t.Error("files that are not encrypted are shown twice")
	}
	ok(t, a.Stop())

	ok(t, p.Protect(p.KeyStore()))
	_, err = p.NewCode(nil)
	ok(t, err)
	ok(t, Convert(p, true))
	a = start()
	if s := place(a); got == nil || got.at != filepath.Join(p.Runtime, "files") || s.Addr != got.at || s.Problem != "" {
		t.Fatal(got, s)
	}
	ok(t, a.SetFeature("folder", false))
	if !got.closed || place(a).Name != "" {
		t.Error("still shown")
	}
	ok(t, a.SetFeature("folder", true))
	ok(t, a.Stop())
	if !got.closed {
		t.Error("still shown after the end")
	}
	problem = errors.New("no such thing here")
	a = start()
	if s := place(a); s.Problem != problem.Error() {
		t.Error(s)
	}
	ok(t, a.Stop())
}
