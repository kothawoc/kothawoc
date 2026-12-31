package store

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestVersions(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	b.trash = func(p string) bool { return !strings.HasPrefix(p, "no/") }
	now := time.Now()
	b.now = func() time.Time { now = now.Add(time.Millisecond); return now }
	edit := func(p, text string) {
		a.edit(p, text)
		settleAll(t, a, b)
	}
	list := func() (out []string) {
		for _, v := range b.Versions() {
			out = append(out, fmt.Sprint(v.Path, " ", v.Size))
		}
		return out
	}
	is := func(want ...string) {
		t.Helper()
		if got := list(); strings.Join(got, ", ") != strings.Join(want, ", ") {
			t.Fatal(got, "not", want)
		}
	}
	edit("dir/one", "1")
	edit("no/two", "1")
	is()
	edit("dir/one", "22")
	edit("no/two", "22")
	is("dir/one 1")
	edit("dir/one", "333") // so soon after that only the first of them is kept
	is("dir/one 1")
	now = now.Add(time.Hour)
	edit("dir/one", "4444")
	is("dir/one 3", "dir/one 1")

	// What it is now is kept, however soon that is.
	if err := b.RestoreVersion("dir/one", b.Versions()[1].Time); err != nil {
		t.Fatal(err)
	}
	settleAll(t, a, b)
	if got := same(t, a, b); got["dir/one"] != "1" || got["no/two"] != "22" {
		t.Fatal(got)
	}
	is("dir/one 4", "dir/one 3", "dir/one 1")
	for _, p := range []string{"no/two", "../x", "unknown"} {
		if b.RestoreVersion(p, now) == nil {
			t.Error("restored", p)
		}
	}

	// Also after it was deleted, and what this device writes itself.
	a.del("dir/one")
	settleAll(t, a, b)
	if err := b.RestoreVersion("dir/one", b.Versions()[0].Time); err != nil {
		t.Fatal(err)
	}
	settleAll(t, a, b)
	if got := same(t, a, b); got["dir/one"] != "4444" {
		t.Fatal(got)
	}
	now = now.Add(time.Hour)
	if _, err := b.Write("dir/one", []byte("55555"), nil); err != nil {
		t.Fatal(err)
	}
	is("dir/one 4", "dir/one 4", "dir/one 3", "dir/one 1")

	// They are found again by a new start, and not too many are kept.
	b.versions = nil
	settleAll(t, a, b)
	edit("dir/one", "666666")
	is("dir/one 4", "dir/one 4", "dir/one 3", "dir/one 1")
	for i := range mostVersions + 5 {
		now = now.Add(time.Hour)
		edit("dir/one", strings.Repeat("x", 100+i))
	}
	b.pruneKept()
	if l := list(); len(l) != mostVersions || l[0] != "dir/one 123" {
		t.Error(len(l), l)
	}
	free := int64(800)
	b.free = func() (int64, error) { return free, nil }
	b.pruned = time.Time{}
	b.pruneKept()
	if l := list(); len(l) == 0 || len(l) >= mostVersions || l[0] != "dir/one 123" {
		t.Error("room", l)
	}
	now = now.Add(31 * 24 * time.Hour)
	b.pruneKept()
	is()
}
