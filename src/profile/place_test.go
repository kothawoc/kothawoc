package profile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultPlace(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_STATE_HOME", "relative") // must be ignored
	t.Setenv("XDG_RUNTIME_DIR", h+"/run")
	want := Place{h + "/.local/share/personalsync/default", h + "/.local/state/personalsync/default", h + "/run/personalsync/default"}
	got, err := Default()
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	if got, _ = Default(); got.Runtime != want.State {
		t.Fatal(got)
	}
	t.Setenv("XDG_DATA_HOME", h+"/d")
	if got, _ = Default(); got.Data != h+"/d/personalsync/default" {
		t.Fatal(got)
	}
	p, err := OpenAt(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{p.Dir, p.State, p.Runtime} {
		if s, err := os.Stat(d); err != nil || s.Mode().Perm() != 0o700 {
			t.Fatal(d, s, err)
		}
	}
	if _, err := os.Stat(filepath.Join(want.Data, keyFile)); err != nil {
		t.Fatal(err)
	}
}

// Programs that start at the same time must end up with the same key.
func TestCreatedOnce(t *testing.T) {
	dir := t.TempDir()
	out := make(chan string, 16)
	for range cap(out) {
		go func() {
			p, err := Open(dir)
			if err != nil {
				out <- err.Error()
				return
			}
			pass, err := p.AppPassword()
			if err != nil {
				pass = err.Error()
			}
			out <- p.ID.Onion() + pass
		}()
	}
	first := <-out
	for range cap(out) - 1 {
		if s := <-out; s != first {
			t.Fatal(s, first)
		}
	}
}
