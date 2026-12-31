package app

import (
	"slices"
	"testing"
)

func TestDeletedFiles(t *testing.T) {
	a, b := linked(t)
	a.write("note.txt", "text")
	ok(t, a.folder.MkdirAll("mail/main/state"))
	a.write("mail/main/state/x", "not for this")
	until(t, "synced", func() bool { return b.read("note.txt") == "text" && b.read("mail/main/state/x") == "not for this" })
	ok(t, a.folder.Remove("note.txt"))
	ok(t, a.folder.Remove("mail/main/state/x"))
	until(t, "deleted", func() bool {
		_, err1 := b.folder.Lstat("note.txt")
		_, err2 := b.folder.Lstat("mail/main/state/x")
		return err1 != nil && err2 != nil
	})
	// The device where it was deleted has nothing left, and asks the other.
	for _, d := range []*dev{a, b} {
		if l := d.Deleted(); len(l) != 1 || l[0].Path != "note.txt" {
			t.Fatal(l)
		}
	}
	ok(t, a.Restore("note.txt"))
	until(t, "back", func() bool { return a.read("note.txt") == "text" && b.read("note.txt") == "text" })
	if l := slices.Concat(a.Deleted(), b.Deleted()); len(l) != 0 {
		t.Error(l)
	}
	if a.Restore("other") == nil {
		t.Error("restored nothing")
	}
}
