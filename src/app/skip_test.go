package app

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"personalsync/store"
)

func TestSkip(t *testing.T) {
	a, b := linked(t)
	a.write("photos.txt", "stays")
	ok(t, a.folder.MkdirAll("video"))
	a.write("video/film", strings.Repeat("film", 1000))
	until(t, "synced", func() bool { return strings.HasPrefix(b.read("video/film"), "film") })
	ok(t, b.SetSkip([]string{"video/"}, 1000))
	until(t, "removed here", func() bool { _, err := b.folder.Lstat("video"); return err != nil })
	if s := b.state().Skip; !slices.Equal(s.Folders, []string{"video"}) || s.Waiting != 0 {
		t.Errorf("%+v", s)
	}
	a.write("small", "1")
	a.write("large", strings.Repeat("x", 2000))
	until(t, "small one synced", func() bool { return b.read("small") == "1" })
	if !strings.HasPrefix(a.read("video/film"), "film") || strings.HasPrefix(b.read("large"), "x") {
		t.Fatal(b.read("large"))
	}
	for _, f := range []string{"mail", "calendars/x", "devices", ".sync", ".."} {
		if b.SetSkip([]string{f}, 0) == nil {
			t.Error(f, "was left out")
		}
	}
	ok(t, b.SetSkip(nil, 0))
	until(t, "all fetched again", func() bool {
		return strings.HasPrefix(b.read("video/film"), "film") && strings.HasPrefix(b.read("large"), "x")
	})
}

func names(l []ElsewhereItem) (out []string) {
	for _, it := range l {
		out = append(out, fmt.Sprintf("%s %v %d %d", it.Name, it.Folder, it.Files, it.Bytes)+it.Away)
	}
	return out
}

func TestElsewhere(t *testing.T) {
	a, b := linked(t)
	ok(t, b.SetSkip([]string{"video"}, 1000))
	for p, n := range map[string]int{"video/old/one": 10, "video/old/two": 20, "video/film": 30, "big": 2000, "small": 5} {
		ok(t, a.folder.MkdirAll(path.Dir(p)))
		a.write(p, strings.Repeat("x", n))
	}
	until(t, "small one synced", func() bool { return b.read("small") == "xxxxx" })
	is := func(folder string, want ...string) {
		t.Helper()
		var got []string
		until(t, folder+" listed", func() bool {
			l, err := b.Elsewhere(folder)
			ok(t, err)
			got = names(l)
			return slices.Equal(got, want)
		})
	}
	is("", "video true 3 60", "big false 1 2000")
	is("video", "old true 2 30", "film false 1 30")
	is("/video/old/", "one false 1 10", "two false 1 20")
	is("nothing")

	ok(t, b.Want("video/old", true))
	ok(t, b.Want("big", true))
	until(t, "fetched", func() bool { return len(b.read("video/old/two")) == 20 && len(b.read("big")) == 2000 })
	is("", "video true 1 30")
	// From now on they are like all others, in both directions.
	a.write("video/old/one", "new")
	b.write("video/old/three", "3")
	b.write("video/mine", "stays here")
	until(t, "changes synced", func() bool { return b.read("video/old/one") == "new" && a.read("video/old/three") == "3" })
	if _, err := a.folder.Lstat("video/mine"); err == nil {
		t.Error("a file in a folder that is left out was synced")
	}

	ok(t, b.Want("video/old", false))
	until(t, "removed here again", func() bool { _, err := b.folder.Lstat("video/old"); return err != nil })
	if a.read("video/old/one") != "new" || a.read("video/old/three") != "3" || b.read("video/mine") != "stays here" {
		t.Error("lost")
	}
	if b.Want("video/old", false) == nil {
		t.Error("not one of them")
	}
	ok(t, b.Want("video", true)) // all of it
	if s := b.state().Skip; len(s.Folders) != 0 {
		t.Error(s)
	}
	ok(t, b.SetSkip(nil, 0))
	if s := b.state().Skip; len(s.Except) != 0 {
		t.Error(s)
	}
	until(t, "all there", func() bool { return a.read("video/mine") == "stays here" && len(b.read("video/film")) == 30 })
	// One file is removed here, and comes back.
	a.write("big", strings.Repeat("y", 3000))
	until(t, "changed", func() bool { return len(b.read("big")) == 3000 })
	if b.Want("mail/x", false) == nil || b.Want("nothing", false) == nil {
		t.Error("left out")
	}
	ok(t, b.Want("big", false))
	until(t, "removed here", func() bool { _, err := b.folder.Lstat("big"); return err != nil })
	is("", "big false 1 3000")
	ok(t, b.Want("big", true))
	until(t, "back", func() bool { return len(b.read("big")) == 3000 })
	if len(a.read("big")) != 3000 || len(b.state().Skip.Files) != 0 {
		t.Error("lost", b.state().Skip)
	}

	// What it had is remembered while it is away.
	ok(t, b.SetSkip([]string{"video"}, 1000))
	ok(t, b.Want("big", false))
	is("", "video true 5 64", "big false 1 3000")
	until(t, "remembered", func() bool {
		l, _ := b.lastLeft(a.Profile.ID, "", store.Skip{Folders: []string{"video"}, Larger: 1000})
		return len(l) == 2
	})
	a.Stop()
	until(t, "gone", func() bool { return len(b.node.Links()) == 0 })
	is("", "video true 5 64a", "big false 1 3000a")
	is("video/old", "one false 1 3a", "three false 1 1a", "two false 1 20a")
	c := newDev(t, "c")
	if _, err := c.Elsewhere(""); err == nil {
		t.Error("nobody to ask")
	}
}

func TestStorageFull(t *testing.T) {
	a, b := newDev(t, "a"), newDev(t, "b")
	b.Stop()
	var free atomic.Int64
	free.Store(5 << 30)
	b.free = func() (int64, error) { return free.Load(), nil }
	p, err := b.Profile.Reopen()
	ok(t, err)
	b.start(p)
	pair(a, b)
	a.phase("done")
	until(t, "known", func() bool { return b.state().Space == Space{Free: 5 << 30} })
	free.Store(store.Reserve + 1<<20)
	until(t, "low", func() bool { return b.state().Space.Low })
	if n := <-b.notes; n.ID != "space" {
		t.Error(n)
	}
	a.write("big", strings.Repeat("x", 3<<20))
	a.write("small", "x")
	until(t, "small one synced", func() bool { return b.read("small") == "x" })
	time.Sleep(300 * time.Millisecond)
	if len(b.read("big")) == 3<<20 {
		t.Error("fetched all the same")
	}
	free.Store(2 << 30)
	until(t, "big one synced", func() bool { return len(b.read("big")) == 3<<20 })
	if b.state().Space.Low || len(b.notes) != 0 {
		t.Error("still low")
	}
}
