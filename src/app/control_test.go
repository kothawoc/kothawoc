package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"personalsync/profile"
)

func TestLongPath(t *testing.T) {
	d := newDev(t, "a")
	dir := filepath.Join(t.TempDir(), strings.Repeat("long", 40))
	ok(t, os.MkdirAll(dir, 0o700))
	d.Profile.Runtime = dir
	d.serveControl()
	p := &profile.Profile{}
	p.Runtime = dir
	var s State
	ok(t, Ask(p, Request{Do: "state"}, &s))
	if s.ID == "" || s.GroupSpace.Most != mostPosts {
		t.Errorf("%+v", s.GroupSpace)
	}
	p.Runtime = dir + "x"
	if Ask(p, Request{Do: "state"}, &s) != ErrNotRunning {
		t.Error("no error")
	}
}

func TestGroupSpace(t *testing.T) {
	anna := somebody(t, "Anna")
	g := anna.create(Request{Name: "G", Kind: "public"})
	big := strings.Repeat(strings.Repeat("x", 70)+"\n", 3000) // 0.2 MB
	for range 60 {
		anna.App.write(g, "", big, "", nil)
	}
	if n := anna.state().GroupSpace.Used; n < 12 {
		t.Fatal(n)
	}
	anna.call(Request{Do: "group.space", Larger: 10})
	if s := anna.state().GroupSpace; s.Used > 10 || s.Used < 7 || s.Most != 10 {
		t.Error(s)
	}
	if _, err := anna.Call(Request{Do: "group.space", Larger: 1}); err == nil {
		t.Error("too little")
	}
	anna.postSpace.Store(0)
	ok(t, anna.loadPostSpace())
	if anna.postSpace.Load() != 10 {
		t.Error("not saved")
	}
}
