package app

import (
	"testing"
)

func TestOldVersions(t *testing.T) {
	a, b := linked(t)
	a.write("note.txt", "first")
	until(t, "synced", func() bool { return b.read("note.txt") == "first" })
	a.write("note.txt", "changed")
	until(t, "changed", func() bool { return b.read("note.txt") == "changed" })
	// The one where it was changed has nothing, and asks the other.
	l := a.Versions()
	if len(l) != 1 || l[0].Path != "note.txt" || l[0].Size != 5 || l[0].Device != b.id() {
		t.Fatal(l)
	}
	if l := b.Versions(); len(l) != 1 || l[0].Device != "" {
		t.Fatal(l)
	}
	a.call(Request{Do: "version.restore", Version: l[0]})
	until(t, "back", func() bool { return a.read("note.txt") == "first" && b.read("note.txt") == "first" })
	if l := b.Versions(); len(l) != 2 || l[0].Size != 7 {
		t.Error(l)
	}
	wrong := l[0]
	wrong.Path = "other"
	if _, err := a.Call(Request{Do: "version.restore", Version: wrong}); err == nil {
		t.Error("restored nothing")
	}
}
