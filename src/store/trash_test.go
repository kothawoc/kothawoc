package store

import (
	"strings"
	"testing"
	"time"
)

func TestTrash(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	free := int64(4000)
	b.trash = func(p string) bool { return !strings.HasPrefix(p, "no/") }
	b.free = func() (int64, error) { return free, nil }
	for _, p := range []string{"dir/one", "no/two", "three"} {
		a.edit(p, "text of "+p)
	}
	a.edit("large", strings.Repeat("x", 1200))
	settleAll(t, a, b)
	for _, p := range []string{"dir/one", "no/two", "large"} {
		a.del(p)
	}
	settleAll(t, a, b)
	same(t, a, b)
	paths := func() (out []string) {
		for _, d := range b.Deleted() {
			out = append(out, d.Path)
		}
		return out
	}
	if l := b.Deleted(); len(l) != 1 || l[0].Path != "dir/one" || l[0].Size != 15 {
		t.Fatal(l)
	}
	for _, p := range []string{"no/two", "three", "large", "../x", "unknown"} {
		if b.Restore(p) == nil {
			t.Errorf("%s restored", p)
		}
	}
	if err := b.Restore("dir/one"); err != nil {
		t.Fatal(err)
	}
	settleAll(t, a, b)
	if got := same(t, a, b); got["dir/one"] != "text of dir/one" || len(got) != 2 || len(paths()) != 0 {
		t.Fatal(got, paths())
	}

	// Not over a new file, which is not lost either.
	a.del("three")
	settleAll(t, a, b)
	b.write("three", "new")
	if b.Restore("three") == nil {
		t.Error("replaced a new file")
	}
	settleAll(t, a, b)
	if got := same(t, a, b); got["three"] != "new" {
		t.Fatal(got)
	}

	// Too much: the oldest goes. Too old: all.
	now := time.Now()
	b.now = func() time.Time { now = now.Add(time.Minute); return now }
	free = 3000
	for _, p := range []string{"p1", "p2", "p3"} {
		a.edit(p, strings.Repeat(p, 200))
		settleAll(t, a, b)
		a.del(p)
		settleAll(t, a, b)
	}
	b.pruneKept()
	if l := paths(); strings.Join(l, " ") != "p3 p2" {
		t.Error(l)
	}
	now = now.Add(31 * 24 * time.Hour)
	b.pruneKept()
	if l := paths(); len(l) != 0 {
		t.Error(l)
	}
	if l, _ := b.disk.ReadDir(trashDir); len(l) != 0 {
		t.Error("left", l)
	}
}
