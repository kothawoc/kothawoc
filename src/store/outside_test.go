package store

import (
	"errors"
	"testing"
)

// Two of a friend's devices fetch the same from the owner, in any order.
func TestTake(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	take := func(d *dev, text string, at int64, sent *Record) {
		t.Helper()
		var err error
		if text == "" {
			err = d.TakeGone("x.txt", at, sent)
		} else {
			err = d.Take("x.txt", []byte(text), at, sent)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	is := func(d *dev, want string, theirs bool) Record {
		t.Helper()
		r, _ := d.Last("x.txt")
		got, _, _ := d.Read("x.txt")
		if string(got) != want || r.Theirs() != theirs {
			t.Fatalf("%q %v, want %q %v", got, r.Theirs(), want, theirs)
		}
		return r
	}
	take(a, "", 50, nil) // never had it
	if a.Known("x.txt") {
		t.Error("a deletion of nothing")
	}
	take(a, "one", 100, nil)
	take(a, "two", 200, nil)
	take(b, "two", 200, nil)
	take(b, "one", 100, nil) // late, from a device that is behind
	ra, rb := is(a, "two", true), is(b, "two", true)
	if !ra.equal(rb) {
		t.Errorf("not the same version: %+v %+v", ra, rb)
	}
	// What the user changes stays until the owner has it.
	a.edit("x.txt", "mine")
	mine := is(a, "mine", false)
	if mine.Seen() != 200 {
		t.Error(mine.Seen())
	}
	take(a, "three", 300, nil)
	is(a, "mine", false)
	take(a, "mine and three", 400, &mine)
	is(a, "mine and three", true)
	// Unless it was changed again since it was sent.
	a.edit("x.txt", "more")
	sent := is(a, "more", false)
	a.edit("x.txt", "even more")
	take(a, "more", 500, &sent)
	is(a, "even more", false)
	// Taken back.
	if err := a.Settle("x.txt"); err != nil {
		t.Fatal(err)
	}
	take(a, "mine and three", 400, nil)
	is(a, "mine and three", true)
	take(a, "", 600, nil)
	if r, _ := a.Last("x.txt"); !r.Deleted || !r.Theirs() {
		t.Errorf("%+v", r)
	}
	take(a, "mine and three", 400, nil) // late again
	if _, ok := a.Stat("x.txt"); ok {
		t.Error("came back")
	}
	if a.Take("../x", nil, 1, nil) == nil {
		t.Error("took a bad name")
	}
}

func TestCombine(t *testing.T) {
	d := newDev(t, 1)
	put := func(text string) Record {
		t.Helper()
		r, err := d.Write("x.txt", []byte(text), nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	one := put("one")
	two := put("two")
	if _, err := d.Combine("x.txt", one.Modified, nil); !errors.Is(err, ErrNewer) {
		t.Error("deleted what was changed since", err)
	}
	if r, err := d.Combine("x.txt", two.Modified, []byte("three")); err != nil || r.Size != 5 {
		t.Error(r, err)
	}
	r, _ := d.Stat("x.txt")
	if r, err := d.Combine("x.txt", r.Modified, nil); err != nil || !r.Deleted {
		t.Error(r, err)
	}
	if r, err := d.Combine("x.txt", r.Modified, nil); err != nil || !r.Deleted {
		t.Error("deleted twice", r, err)
	}
	if r, err := d.Combine("x.txt", r.Modified, []byte("again")); err != nil || r.Deleted {
		t.Error(r, err)
	}
}
