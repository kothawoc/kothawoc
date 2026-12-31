package mailtest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"personalsync/identity"
	"personalsync/mail"
	"personalsync/store"
)

// Device is one device's files and mail server.
type Device struct {
	t     *testing.T
	Dir   string
	Files *store.Store
	Sync  *mail.Syncer
	Program
}

func NewDevice(t *testing.T, n byte, server mail.Server, p Program) *Device {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
	files, err := store.Open(dir, identity.ID{n}, store.Options{Log: log, Merge: mail.Merger{}, Keep: mail.Keep})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { files.Close() })
	d := &Device{t: t, Dir: dir, Files: files, Program: p}
	d.Use(server, n)
	return d
}

// Use replaces the mail server.
func (d *Device) Use(server mail.Server, n byte) {
	log := slog.New(slog.NewTextHandler(d.t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
	if s, ok := server.(interface{ UseBodies(mail.Bodies) }); ok {
		s.UseBodies(mail.OpenBodies(d.Files))
	}
	d.Sync = &mail.Syncer{Files: d.Files, Server: server, Device: string('a' + rune(n)), Log: log}
}

func (d *Device) step() {
	d.t.Helper()
	if err := d.Sync.Sync(); err != nil {
		d.t.Fatal(err)
	}
}

// Pull copies what from has.
func (d *Device) Pull(from *Device) {
	d.t.Helper()
	_, list := from.Files.Since(store.Cursor{})
	for _, c := range list {
		_, err := d.Files.Apply(context.Background(), c.Record, func(_ context.Context, r store.Record, _ int64) (io.ReadCloser, error) {
			return from.Files.OpenContent(r.Path, r.Hash)
		})
		if errors.Is(err, store.ErrGone) { // just deleted there, so look again
			d.Pull(from)
			return
		}
		if err != nil {
			d.t.Fatal(err)
		}
	}
}

// Settle syncs until nothing changes.
func Settle(t *testing.T, ds ...*Device) {
	t.Helper()
	for range 4 {
		for _, d := range ds {
			d.step()
		}
		for _, d := range ds {
			for _, from := range ds {
				if from != d {
					d.Pull(from)
				}
			}
		}
	}
	for _, d := range ds {
		d.step()
	}
}

func (d *Device) view() []string {
	d.t.Helper()
	l, err := d.View()
	if err != nil {
		d.t.Fatal(err)
	}
	return l
}

// Same checks that all devices show the same, and returns it.
func Same(t *testing.T, ds ...*Device) []string {
	t.Helper()
	want := ds[0].view()
	for _, d := range ds[1:] {
		if got := d.view(); !slices.Equal(got, want) {
			t.Fatalf("devices differ:\n%s\n--- and ---\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
		}
	}
	return want
}

// Count counts the files below a folder of the user's mail.
func (d *Device) Count(dir string) (n int) {
	filepath.WalkDir(filepath.Join(d.Files.Folder(), mail.Root, dir), func(_ string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			n++
		}
		return nil
	})
	return n
}

// Run checks a new, empty server, with p as a mail program connected to it.
// The other device is a Memory.
func Run(t *testing.T, server mail.Server, p Program) {
	a := NewDevice(t, 1, server, p)
	mem := NewMemory()
	b := NewDevice(t, 2, mem, mem)
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// check settles, then looks for lines starting with want, and not with "-".
	check := func(what string, want ...string) {
		t.Helper()
		Settle(t, a, b)
		got := Same(t, a, b)
		for _, w := range want {
			w, not := strings.CutPrefix(w, "-")
			if slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, w) }) == not {
				t.Fatalf("%s: want %q (absent: %v) in\n%s", what, w, not, strings.Join(got, "\n"))
			}
		}
	}

	check("start", "Inbox", "Sent", "Trash")
	ok(a.Append("Inbox", "one"))
	ok(b.Append("Inbox", "two", `\Seen`))
	ok(b.Append("Inbox", "three"))
	check("new mail", "Inbox: one []", `Inbox: two [\seen]`, "Inbox: three []")

	ok(a.Flag("Inbox", "one", `\Seen`, true))
	ok(b.Flag("Inbox", "one", `\Flagged`, true))
	ok(b.Move("Inbox", "one", "Sent"))
	ok(a.Flag("Inbox", "two", `\Seen`, false))
	ok(b.Flag("Inbox", "two", `$label1`, true))
	check("separate changes", `Sent: one [\flagged \seen]`, "Inbox: two [$label1]", "-Inbox: one")
	ok(a.Move("Sent", "one", "Inbox"))
	check("move back", `Inbox: one [\flagged \seen]`, "-Sent: one")

	ok(a.Copy("Inbox", "three", "Trash"))
	check("copy", "Inbox: three", "Trash: three")
	if a.Count("messages") != 3 || b.Count("messages") != 3 {
		t.Fatal("a copy needs no message file of its own")
	}
	ok(b.Delete("Inbox", "three"))
	check("delete one of two", "-Inbox: three", "Trash: three")
	ok(a.Delete("Trash", "three"))
	check("delete the last", "-Trash: three")
	if n, m := a.Count("messages"), b.Count("messages"); n != 2 || m != 2 {
		t.Fatalf("%d and %d message files, deleted mail must not stay", n, m)
	}

	ok(a.Delete("Inbox", "two"))
	ok(b.Flag("Inbox", "two", `\Seen`, true))
	check("changed here, deleted there: kept", "Inbox: two")

	ok(a.CreateFolder("Work/Plans"))
	check("empty folder", "Work", "Work/Plans")
	ok(b.Move("Inbox", "two", "Work/Plans"))
	check("move to new folder", "Work/Plans: two")
	ok(a.HideFolder("Work/Plans", true))
	check("unsubscribe", "Work/Plans (hidden)")
	ok(b.HideFolder("Work/Plans", false))
	check("subscribe elsewhere", "-Work/Plans (hidden)", "Work/Plans")
	ok(b.HideFolder("Work", true))
	check("unsubscribe elsewhere", "Work (hidden)", "-Work/Plans (hidden)")
	ok(a.RenameFolder("Work/Plans", "Done"))
	check("rename", "-Done (hidden)", "Done: two", "-Work/Plans", "Work")
	ok(b.RenameFolder("Done", "Old"))
	check("rename elsewhere", "Old: two", "-Done")
	ok(b.Append("Old", "four"))
	ok(a.DeleteFolder("Old"))
	check("a new message saves a deleted folder", "Old: four", "-Old: two")
	ok(a.DeleteFolder("Old"))
	check("delete folder", "-Old")
	ok(b.DeleteFolder("Work"))
	check("delete empty folder", "-Work")

	// Undone updates leave nothing behind.
	before := Same(t, a, b)
	if err := server.Update(func(tx mail.Tx) error {
		list, err := tx.Changes()
		if err != nil {
			return err
		}
		for _, m := range list {
			if !m.Gone && m.Key == "" {
				t.Error("unexpected change")
			}
		}
		if _, err := tx.AddFolder(mail.Folder{Name: "Never"}); err != nil {
			return err
		}
		if _, err := tx.Add(mail.State{Folder: "Never"}, []byte(Text("never"))); err != nil {
			return err
		}
		return io.ErrUnexpectedEOF
	}); err != io.ErrUnexpectedEOF {
		t.Fatal(err)
	}
	if after := Same(t, a, b); !slices.Equal(before, after) {
		t.Fatalf("not undone: %v", after)
	}
	check("end", `Inbox: one [\flagged \seen]`)

	// A new device, or a server whose store was deleted, gets everything.
	mem2 := NewMemory()
	b.Program = mem2
	b.Use(mem2, 2)
	files := b.Count("")
	Settle(t, b)
	if Same(t, a, b); b.Count("") != files {
		t.Fatal("filling a new server changed the files")
	}
}
