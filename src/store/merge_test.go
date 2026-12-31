package store

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func todo(summary string, comments ...string) string {
	s := "BEGIN:VCALENDAR\r\nPRODID:x\r\nVERSION:2.0\r\nBEGIN:VTODO\r\nDTSTAMP:20260101T000000Z\r\nUID:1\r\nSUMMARY:" + summary + "\r\n"
	for _, c := range comments {
		s += "COMMENT:" + c + "\r\n"
	}
	return s + "END:VTODO\r\nEND:VCALENDAR\r\n"
}

func details(content string) (summary string, comments []string) {
	for l := range strings.SplitSeq(content, "\r\n") {
		if s, ok := strings.CutPrefix(l, "SUMMARY:"); ok {
			summary = s
		} else if s, ok := strings.CutPrefix(l, "COMMENT:"); ok {
			comments = append(comments, s)
		}
	}
	return
}

func TestSeparateEditsMerge(t *testing.T) {
	a, b, c := newDev(t, 1), newDev(t, 2), newDev(t, 3)
	a.edit("t.ics", todo("s"))
	settleAll(t, a, b, c)
	a.edit("t.ics", todo("renamed"))
	for i := range 40 { // many edits while away must not lose the shared version
		b.edit("t.ics", todo("s", fmt.Sprint("edit", i)))
	}
	c.pull(a, nil)
	c.pull(b, nil)
	settleAll(t, a, b, c)
	got := same(t, a, b, c)
	if len(got) != 1 || got["t.ics"] != todo("renamed", "edit39") {
		t.Fatalf("got %q", got)
	}
	// A clash keeps both.
	a.edit("t.ics", todo("a", "edit39", "from a"))
	time.Sleep(3 * time.Millisecond)
	b.edit("t.ics", todo("b", "edit39", "from b"))
	settleAll(t, a, b, c)
	got = same(t, a, b, c)
	if s, cs := details(got["t.ics"]); len(got) != 2 || s != "b" || !slices.Equal(cs, []string{"edit39", "from b", "from a"}) {
		t.Fatalf("got %q", got)
	}
}

func TestHistorySurvivesRestart(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("t.ics", todo("s"))
	a.edit("gone.ics", todo("gone"))
	settleAll(t, a, b)
	a.del("gone.ics")
	settleAll(t, a, b)
	for i, d := range []*dev{a, b} {
		d.Close()
		d.open(byte(i + 1))
	}
	if l, _ := os.ReadDir(a.file(historyDir)); len(l) != 1 {
		t.Errorf("%d versions kept, want only the one in use", len(l))
	}
	a.edit("t.ics", todo("s", "a"))
	b.edit("t.ics", todo("new"))
	settleAll(t, a, b)
	if got := same(t, a, b); len(got) != 1 || got["t.ics"] != todo("new", "a") {
		t.Fatalf("got %q", got)
	}
}

func TestReadWriteRemove(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	refuse := errors.New("refused")
	if _, _, err := a.Read("x/n"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	r, err := a.Write("x/n", []byte("one"), func(cur *Record) error {
		if cur != nil {
			return refuse
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.write("x/n", "edited outside, not scanned")
	allow := func(cur *Record) error {
		if cur == nil || cur.Hash != r.Hash {
			return refuse
		}
		return nil
	}
	if _, err := a.Write("x/n", []byte("two"), allow); err != refuse {
		t.Fatalf("overwrote a change: %v", err)
	}
	if err := a.Remove("x/n", allow); err != refuse {
		t.Fatalf("removed a change: %v", err)
	}
	if b, _, err := a.Read("x/n"); err != nil || string(b) != "edited outside, not scanned" {
		t.Fatal(string(b), err)
	}
	if _, err := a.Write("x/n", []byte("three"), nil); err != nil {
		t.Fatal(err)
	}
	a.write("xy", "")
	settleAll(t, a, b)
	if l := b.List("x"); len(l) != 1 || l[0].Path != "x/n" {
		t.Fatalf("got %v", l)
	}
	if err := b.Remove("x/n", nil); err != nil {
		t.Fatal(err)
	}
	if err := b.Remove("x/n", nil); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	settleAll(t, a, b)
	expect(t, a, map[string]string{"xy": ""})
	for _, p := range []string{"../x", ".sync/index", "", "/x"} {
		if _, err := a.Write(p, nil, nil); err == nil {
			t.Errorf("wrote %q", p)
		}
	}
}

// Like TestRandomHistories, for files that can be merged. Every detail written
// must still be somewhere unless a device that had it took it out.
func TestRandomMerges(t *testing.T) {
	rounds := 150
	if n, err := strconv.Atoi(os.Getenv("STORE_ROUNDS")); err == nil {
		rounds = n
	}
	merged := make(chan int, rounds)
	t.Run("all", func(t *testing.T) {
		for seed := range rounds {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				rng := rand.New(rand.NewPCG(uint64(seed), 11))
				ds := []*dev{newDev(t, 1), newDev(t, 2), newDev(t, 3)}
				for _, d := range ds {
					skew := time.Duration(rng.Int64N(int64(48*time.Hour))) - 24*time.Hour
					d.now = func() time.Time { return time.Now().Add(skew) }
				}
				ds[0].edit("t.ics", todo("start"))
				settleAll(t, ds...)
				written, dropped := map[string]bool{}, map[string]bool{}
				for step := range 50 {
					d := ds[rng.IntN(3)]
					if rng.IntN(3) == 0 {
						if src := ds[rng.IntN(3)]; src != d {
							d.pull(src, rng)
						}
						continue
					}
					b, _, err := d.Read("t.ics")
					if err != nil {
						t.Fatal(err)
					}
					sum, cs := details(string(b))
					switch rng.IntN(3) {
					case 0:
						dropped[sum] = true
						sum = fmt.Sprint("s", step)
						written[sum] = true
					case 1:
						c := fmt.Sprint("c", step)
						cs = append(cs, c)
						written[c] = true
					case 2:
						if len(cs) == 0 {
							continue
						}
						i := rng.IntN(len(cs))
						dropped[cs[i]] = true
						cs = slices.Delete(cs, i, i+1)
					}
					if _, err := d.Write("t.ics", []byte(todo(sum, cs...)), nil); err != nil {
						t.Fatal(err)
					}
				}
				settleAll(t, ds...)
				got := same(t, ds...)
				left := map[string]bool{}
				for _, c := range got {
					s, cs := details(c)
					left[s] = true
					for _, c := range cs {
						left[c] = true
					}
				}
				for w := range written {
					if !left[w] && !dropped[w] {
						t.Errorf("lost %q, have %q", w, slices.Collect(maps.Values(got)))
					}
				}
				merged <- len(got) - 1
			})
		}
	})
	close(merged)
	clean, copies := 0, 0
	for n := range merged {
		copies += n
		if n == 0 {
			clean++
		}
	}
	t.Logf("%d of %d histories needed no conflict copy; %d copies in all", clean, rounds, copies)
}

func TestImportedEverywhere(t *testing.T) {
	a, b, c := newDev(t, 1), newDev(t, 2), newDev(t, 3)
	when := time.UnixMilli(1e12)
	add := func(d *dev, p string) bool {
		t.Helper()
		ok, err := d.Import(p, []byte("same"), when)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for _, p := range []string{"deleted", "changed", "kept"} {
		if !add(a, p) || add(a, p) {
			t.Fatal("import once")
		}
	}
	a.del("deleted")
	a.edit("changed", "new")
	if add(a, "deleted") || !a.Known("deleted") || a.Known("other") {
		t.Fatal("a deleted file is still known")
	}
	// The others were away and import the same later.
	for _, d := range []*dev{b, c} {
		for _, p := range []string{"deleted", "changed", "kept"} {
			add(d, p)
		}
	}
	settleAll(t, a, b, c)
	same(t, a, b, c)
	expect(t, c, map[string]string{"changed": "new", "kept": "same"})
}
