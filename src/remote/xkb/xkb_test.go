package xkb

import (
	"os/exec"
	"testing"
)

func TestLayouts(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	const shift, altgr, ctrl = 42, 100, 29
	type step struct {
		code uint16
		want string // "dead" if nothing is typed
	}
	for _, c := range []struct {
		names []string
		with  []uint16
		steps []step
	}{
		{[]string{"", "", "gb"}, nil, []step{{16, "q"}, {43, "#"}, {28, ""}, {1, ""}, {57, " "}, {105, ""}}},
		{[]string{"", "", "gb"}, []uint16{shift}, []step{{4, "£"}, {3, "\""}, {16, "Q"}}},
		{[]string{"", "", "gb"}, []uint16{altgr}, []step{{5, "€"}}},
		{[]string{"", "", "gb"}, []uint16{ctrl}, []step{{46, "c"}}},
		{[]string{"", "", "de"}, nil, []step{{21, "z"}, {26, "ü"}, {13, "dead"}, {18, "é"}, {18, "e"}}},
		{[]string{"", "", "ru"}, nil, []step{{16, "й"}}},
	} {
		l, err := New("", c.names)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range c.with {
			if s, dead := l.Key(m, true); s != "" || dead {
				t.Error("a modifier types", s, dead)
			}
		}
		for _, s := range c.steps {
			got, dead := l.Key(s.code, true)
			l.Key(s.code, false)
			if dead {
				got = "dead"
			}
			if got != s.want {
				t.Errorf("%v with %v: key %d types %q, not %q", c.names, c.with, s.code, got, s.want)
			}
		}
		l.Reset()
		if s, _ := l.Key(30, true); len(c.with) > 0 && s != "a" {
			t.Errorf("still held: %q", s)
		}
		l.Close()
		l.Key(30, true) // does no harm
	}
	l, err := New("", []string{"", "", "gb,ru"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Set(1, 0)
	if s, _ := l.Key(4, true); s != "£" {
		t.Errorf("%q", s)
	}
	l.Set(0, 1)
	if s, _ := l.Key(16, true); s != "й" {
		t.Errorf("%q", s)
	}
}

func TestText(t *testing.T) {
	b, err := exec.Command("xkbcli", "compile-keymap", "--layout", "gb").Output()
	if err != nil {
		t.Skip("no xkbcli")
	}
	l, err := New(string(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Key(42, true)
	if s, _ := l.Key(4, true); s != "£" {
		t.Errorf("%q", s)
	}
	if _, err := New("nonsense", nil); err == nil {
		t.Error("nonsense is a layout")
	}
}

func TestGroup(t *testing.T) {
	l, err := New("", []string{"", "", "gb,de,gr"})
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	const shift, y = 42, 21
	typed := func(want string) {
		t.Helper()
		s, _ := l.Key(y, true)
		l.Key(y, false)
		if s != want {
			t.Errorf("%q, not %q", s, want)
		}
	}
	typed("y")
	l.Group(1)
	typed("z")
	l.Key(shift, true)
	typed("Z")
	l.Reset() // it stays, but nothing is held
	typed("z")
	l.Group(2)
	typed("\u03c5")
	l.Group(0)
	typed("y")
}
