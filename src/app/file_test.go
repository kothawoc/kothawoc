package app

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func inFolder(t *testing.T, dir string) string {
	t.Helper()
	l, err := os.ReadDir(dir)
	ok(t, err)
	var out []string
	for _, e := range l {
		out = append(out, e.Name())
	}
	return strings.Join(out, ",")
}

func TestSendFile(t *testing.T) {
	a, b := linked(t)
	big := make([]byte, 5<<20)
	rand.Read(big)
	from := t.TempDir()
	ok(t, os.WriteFile(filepath.Join(from, "photo.tar.gz"), big, 0o600))
	ok(t, os.WriteFile(filepath.Join(from, "empty"), nil, 0o600))
	_, err := a.Call(Request{Do: "file.send", ID: b.id(), Files: []string{filepath.Join(from, "photo.tar.gz"), filepath.Join(from, "empty"), filepath.Join(from, "photo.tar.gz")}})
	ok(t, err)
	if got := inFolder(t, b.received); got != "empty,photo.tar (2).gz,photo.tar.gz" {
		t.Fatal(got)
	}
	if got, _ := os.ReadFile(filepath.Join(b.received, "photo.tar.gz")); !bytes.Equal(got, big) {
		t.Error("content differs")
	}
	if n := <-b.notes; n.From != "a" || !strings.HasPrefix(n.Text, "photo.tar.gz") {
		t.Error(n)
	}
	if s := a.state(); len(s.Transfers) != 0 {
		t.Error(s.Transfers)
	}
	for _, bad := range []string{from, filepath.Join(from, "none"), "relative"} {
		if a.sendPaths(b.id(), []string{bad}) == nil {
			t.Error("sent", bad)
		}
	}
	// The sender cannot choose where it goes.
	ok(t, a.SendFile(b.id(), "../../.ssh/authorized_keys", 1, strings.NewReader("x")))
	if got := inFolder(t, b.received); !strings.HasPrefix(got, "authorized_keys,") {
		t.Error(got)
	}
	// Shorter than said, or the reader fails: nothing is left behind.
	was := inFolder(t, b.received)
	if a.SendFile(b.id(), "short", 10, strings.NewReader("x")) == nil {
		t.Error("sent a part")
	}
	if a.SendFile(b.id(), "bad", 1<<20, failing{}) == nil {
		t.Error("sent after a problem")
	}
	until(t, "clean", func() bool { return inFolder(t, b.received) == was && len(b.state().Transfers) == 0 })
}

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errors.New("disk problem") }

func TestFileRefused(t *testing.T) {
	a, b := linked(t)
	p := b.Profile
	ok(t, b.Stop())
	b.free = func() (int64, error) { return 1 << 30, nil }
	b.start(p)
	relink(a, b)
	err := a.SendFile(b.id(), "x", 1<<40, endless{})
	if err == nil || !strings.Contains(err.Error(), "enough space") {
		t.Error(err)
	}
	ok(t, b.Stop())
	until(t, "gone", func() bool { return len(a.node.Links()) == 0 })
	if err := a.SendFile(b.id(), "x", 1, strings.NewReader("x")); err == nil || !strings.Contains(err.Error(), "b is not connected") {
		t.Error(err)
	}
	b.received = ""
	b.start(p)
	relink(a, b)
	if err := a.SendFile(b.id(), "x", 1<<40, endless{}); err == nil || !strings.Contains(err.Error(), "does not take files") {
		t.Error(err)
	}
}

type endless struct{}

func (endless) Read(b []byte) (int, error) { return len(b), nil }

func TestFileName(t *testing.T) {
	long := strings.Repeat("\u00e9", 300)
	for in, want := range map[string]string{
		"a.txt": "a.txt", "/etc/passwd": "passwd", `C:\x\y.doc`: "y.doc", "..": "file", "": "file", ".bashrc": "bashrc", "a/": "file",
		"a\n\u202egpj.exe": "a gpj.exe", "a:b?.c": "a_b_.c", "\xff\x00x": "x", long + ".jpg": strings.Repeat("\u00e9", 98) + ".jpg",
	} {
		if got := fileName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestClipboard(t *testing.T) {
	a, b := linked(t)
	quiet := func(d *dev) {
		t.Helper()
		select {
		case s := <-d.clips:
			t.Errorf("got %q", s)
		case <-time.After(300 * time.Millisecond):
		}
	}
	a.ClipChanged("before")
	quiet(b)
	// By hand it always works.
	ok(t, a.SendClip(b.id(), "by hand"))
	if got := <-b.clips; got != "by hand" {
		t.Errorf("%q", got)
	}
	if n := <-b.notes; n.Title != "Sent you its clipboard" {
		t.Error(n)
	}
	// Otherwise only if both want it. The other device asks.
	of := func(d *dev) Device { return d.state().Devices[0] }
	question := func() Note {
		t.Helper()
		for {
			select {
			case n := <-b.notes:
				if !n.Gone {
					return n
				}
			case <-time.After(5 * time.Second):
				t.Fatal("does not ask")
			}
		}
	}
	ok(t, a.shareClip(b.id(), true))
	n := question()
	if !of(b).AsksClip || !strings.HasPrefix(n.Title, "Share the clipboard") {
		t.Error(n)
	}
	a.ClipChanged("not yet")
	quiet(b)
	n.Act("no")
	if of(b).AsksClip || of(b).Clipboard {
		t.Error("asks after no")
	}
	relinked := func() {
		for _, l := range a.node.Links() {
			l.Close()
		}
		until(t, "lost", func() bool { return len(a.node.Links()) == 0 && !of(b).ClipThere })
		relink(a, b)
		until(t, "told", func() bool { return of(b).ClipThere })
	}
	relinked()
	if of(b).AsksClip {
		t.Error("asks again without need")
	}
	ok(t, a.shareClip(b.id(), false))
	until(t, "off", func() bool { return !of(b).ClipThere })
	ok(t, a.shareClip(b.id(), true))
	question().Act("yes")
	until(t, "both", func() bool { return of(a).ClipThere && of(a).Clipboard && of(b).Clipboard && !of(b).AsksClip })
	a.ClipChanged("one\n\u00e9")
	if got := <-b.clips; got != "one\n\u00e9" {
		t.Errorf("%q", got)
	}
	// The other device notices its clipboard has changed, which is no news.
	b.ClipChanged("one\n\u00e9")
	quiet(a)
	b.ClipChanged("two")
	if got := <-a.clips; got != "two" {
		t.Errorf("%q", got)
	}
	a.ClipChanged(strings.Repeat("x", mostClip+1))
	quiet(b)
	if a.SendClip(b.id(), "") == nil {
		t.Error("sent nothing")
	}
	ok(t, b.shareClip(a.id(), false))
	until(t, "off there", func() bool { return !of(a).ClipThere })
	a.ClipChanged("three")
	quiet(b)
	// It is forgotten with the device.
	id, _ := a.Profile.Peers()
	ok(t, a.group.Remove(id[0].ID))
	until(t, "forgotten", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return !slices.Contains(a.rules.Clipboard, b.id())
	})
}
