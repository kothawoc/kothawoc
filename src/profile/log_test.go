package profile

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLog(t *testing.T) {
	p, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(old bool) string {
		t.Helper()
		var b strings.Builder
		check(p.ReadLog(&b, old))
		return b.String()
	}
	l, err := p.OpenLog()
	check(err)
	log := slog.New(slog.NewTextHandler(l, nil))
	log.Info("first secret")
	if s := read(false); !strings.Contains(s, "first secret") || l.Path() == "" {
		t.Error(s)
	}
	// The files are encrypted from now on.
	_, err = p.NewCode(nil)
	check(err)
	check(p.Save(storageFile, storage{Encrypted: true}))
	check(l.Begin(p, false))
	log.Info("second secret", "x", "two\nlines")
	check(l.Begin(p, false)) // nothing changes
	log.Info("third secret")
	if s := read(false); strings.Count(s, "\n") != 2 || strings.Contains(s, "first") || !strings.Contains(s, "second secret") || !strings.Contains(s, "third secret") || l.Path() != "" {
		t.Error(s)
	}
	check(l.Close())
	if _, err := l.Write([]byte("x")); err == nil {
		t.Error("written after the end")
	}
	files, _ := filepath.Glob(filepath.Join(p.State, "log*"))
	if len(files) != 1 {
		t.Error(files)
	}
	f, err := os.OpenFile(files[0], os.O_APPEND|os.O_WRONLY, 0)
	check(err)
	f.WriteString("abc") // cut by a crash
	f.Close()
	if b, _ := os.ReadFile(files[0]); strings.Contains(string(b), "secret") {
		t.Error("readable")
	}
	l, err = p.OpenLog()
	check(err)
	defer l.Close()
	if s := read(true); !strings.Contains(s, "third secret") || !strings.HasSuffix(s, "(damaged)\n") || read(false) != "" {
		t.Error(s)
	}
}
