package app

import (
	"slices"
	"strings"
	"testing"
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
