package store

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"personalsync/disk"
)

// sessions pulls like filesync does.
type sessions map[[2]*dev]*pulling

type pulling struct {
	Session
	epoch string
	seq   uint64
}

func (l sessions) pull(d, src *dev, most int) {
	d.t.Helper()
	k := [2]*dev{d, src}
	x := l[k]
	ended := x == nil
	if !ended {
		select {
		case <-x.Ended:
			ended = true
		default:
		}
	}
	if ended {
		x = &pulling{Session: d.Session(src.self)}
		l[k] = x
	}
	epoch, list := src.Since(Cursor{x.epoch, x.seq})
	for i, c := range list {
		if i == most {
			return
		}
		h := &x.Session
		if c.Leaving {
			h = nil
		}
		_, err := d.ApplyFrom(context.Background(), c.Record, func(_ context.Context, r Record, _ int64) (io.ReadCloser, error) {
			return src.OpenContent(r.Path, r.Hash)
		}, h)
		if err != nil && err != ErrGone {
			d.t.Fatal(err)
		}
		x.epoch, x.seq = epoch, c.Seq
	}
}

func (l sessions) settle(ds ...*dev) {
	for range 8 {
		for _, d := range ds {
			d.scan()
			for _, src := range ds {
				if src != d {
					l.pull(d, src, -1)
				}
			}
		}
	}
}

func has(d *dev, p string) bool { _, ok := d.tree()[p]; return ok }

func TestSkipFolder(t *testing.T) {
	a, b, c := newDev(t, 1), newDev(t, 2), newDev(t, 3)
	l := sessions{}
	a.edit("video/big", "1")
	a.edit("notes/n", "n")
	l.settle(a, b)
	if err := b.SetSkip(Skip{Folders: []string{"video/"}}); err != nil {
		t.Fatal(err)
	}
	// c has it, but goes at the same moment. Neither counts for the other.
	l.settle(a, b, c)
	if has(b, "video/big") || !has(a, "video/big") || !has(c, "video/big") || !has(b, "notes/n") {
		t.Fatal(a.tree(), b.tree(), c.tree())
	}
	if k, n := b.Skip(); n != 0 || !slices.Equal(k.Folders, []string{"video"}) {
		t.Error(k, n)
	}

	// Changes and deletions elsewhere do not matter here, and the reverse.
	a.edit("video/big", "2")
	a.edit("video/new", "new")
	b.write("video/mine", "only here")
	b.disk.MkdirAll("video/sub")
	l.settle(a, b, c)
	if has(b, "video/big") || has(b, "video/new") || has(a, "video/mine") || !has(b, "video/mine") {
		t.Fatal(a.tree(), b.tree())
	}

	// Also after a restart.
	b.Close()
	b.open(2)
	l = sessions{}
	l.settle(a, b, c)
	if has(b, "video/big") || a.tree()["video/big"] != "2" {
		t.Fatal(a.tree(), b.tree())
	}

	// Wanted again: everything arrives, both ways.
	if err := b.SetSkip(Skip{}); err != nil {
		t.Fatal(err)
	}
	l.settle(a, b, c)
	if got := same(t, a, b, c); len(got) != 4 || got["video/big"] != "2" || got["video/mine"] != "only here" {
		t.Fatal(got)
	}
}

func TestSkipOnlyCopyStays(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	l := sessions{}
	a.edit("v/x", "from a")
	l.settle(a, b)
	b.edit("v/y", "not synced yet")
	both := Skip{Folders: []string{"v"}}
	if a.SetSkip(both) != nil || b.SetSkip(both) != nil {
		t.Fatal()
	}
	l.settle(a, b)
	if !has(a, "v/x") || !has(b, "v/x") || !has(b, "v/y") {
		t.Fatal("removed although nobody keeps it", a.tree(), b.tree())
	}
	if _, n := b.Skip(); n != 2 {
		t.Error(n)
	}
	// Deleting it by hand here is no deletion for others.
	b.disk.Remove("v/x")
	l.settle(a, b)
	if !has(a, "v/x") {
		t.Fatal("the deletion spread")
	}
	if err := a.SetSkip(Skip{}); err != nil {
		t.Fatal(err)
	}
	l.settle(a, b)
	if len(b.tree()) != 0 || a.tree()["v/y"] != "not synced yet" || !has(a, "v/x") {
		t.Fatal(a.tree(), b.tree())
	}
}

func TestSkipLarge(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	l := sessions{}
	if err := b.SetSkip(Skip{Larger: 10}); err != nil {
		t.Fatal(err)
	}
	a.edit("large", strings.Repeat("x", 11))
	a.edit("grows", "small")
	b.edit("mine", strings.Repeat("y", 20))
	l.settle(a, b)
	a.edit("grows", strings.Repeat("z", 30))
	l.settle(a, b)
	if has(b, "large") || !has(a, "mine") || !has(b, "mine") || b.tree()["grows"] != a.tree()["grows"] {
		t.Fatal(a.tree(), b.tree())
	}
	a.edit("large", "less")
	l.settle(a, b)
	same(t, a, b)
	if err := b.SetSkip(Skip{Folders: []string{"../x"}}); err == nil {
		t.Error("bad path accepted")
	}
}

// A power cut between forgetting a file and removing it, or before.
func TestSkipCrash(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	l := sessions{}
	a.edit("v/x", "x")
	l.settle(a, b)
	if err := b.SetSkip(Skip{Folders: []string{"v"}}); err != nil {
		t.Fatal(err)
	}
	b.disk.Remove("v/x") // removed, and the index has not heard of it
	b.Close()
	b.open(2)
	l = sessions{}
	l.settle(a, b)
	if !has(a, "v/x") || has(b, "v/x") {
		t.Fatal(a.tree(), b.tree())
	}
}

func TestSkipRandom(t *testing.T) {
	// SKIP_SEED=N tries 400 others.
	first, rounds := 0, 40
	if n, err := strconv.Atoi(os.Getenv("SKIP_SEED")); err == nil {
		first, rounds = n, 400
	}
	folders := []string{"p", "q"}
	for seed := first; seed < first+rounds; seed++ {
		rng := rand.New(rand.NewPCG(uint64(seed), 7))
		ds := []*dev{newDev(t, 1), newDev(t, 2), newDev(t, 3)}
		l := sessions{}
		latest := map[string]bool{} // contents that nobody replaced or deleted
		for step := range 60 {
			d := ds[rng.IntN(3)]
			f := folders[rng.IntN(2)]
			p := f + "/" + string(rune('a'+rng.IntN(3)))
			k, _ := d.Skip()
			out := slices.Contains(k.Folders, f)
			old, err := disk.ReadFile(d.disk, p)
			switch n := rng.IntN(12); {
			case n < 3 && !out:
				d.scan()
				text := fmt.Sprintf("seed %d step %d", seed, step)
				d.write(p, text)
				d.scan()
				latest[text] = true
				if err == nil {
					delete(latest, string(old))
				}
			case n == 3 && !out && err == nil:
				d.disk.Remove(p)
				d.scan()
				delete(latest, string(old))
			case n < 6:
				k := Skip{}
				for _, f := range folders {
					if rng.IntN(3) == 0 {
						k.Folders = append(k.Folders, f)
					}
				}
				if err := d.SetSkip(k); err != nil {
					t.Fatal(err)
				}
			case n == 6:
				d.Close()
				d.open(byte(slices.Index(ds, d) + 1))
				for k := range l {
					if k[0] == d || k[1] == d {
						delete(l, k)
					}
				}
			default:
				if src := ds[rng.IntN(3)]; src != d {
					l.pull(d, src, rng.IntN(4))
				}
			}
		}
		check := func(when string) {
			t.Helper()
			for text := range latest {
				if !slices.ContainsFunc(ds, func(d *dev) bool {
					for _, s := range d.tree() {
						if s == text {
							return true
						}
					}
					return false
				}) {
					t.Fatalf("seed %d, %s: %q is nowhere: %v %v %v", seed, when, text, ds[0].tree(), ds[1].tree(), ds[2].tree())
				}
			}
		}
		check("before settling")
		l.settle(ds...)
		check("settled")
		for _, f := range folders {
			var want map[string]string
			for _, d := range ds {
				k, _ := d.Skip()
				got := map[string]string{}
				for p, s := range d.tree() {
					if strings.HasPrefix(strings.TrimPrefix(p, conflicts+"/"), f+"/") {
						got[p] = s
					}
				}
				if slices.Contains(k.Folders, f) {
					continue
				}
				if want == nil {
					want = got
				} else if fmt.Sprint(want) != fmt.Sprint(got) {
					t.Fatalf("seed %d: those that keep %s differ: %v, %v", seed, f, want, got)
				}
			}
			if want == nil {
				continue
			}
			for _, d := range ds {
				if k, _ := d.Skip(); slices.Contains(k.Folders, f) {
					for p := range d.tree() {
						if strings.HasPrefix(p, f+"/") {
							t.Fatalf("seed %d: %s stays, although others keep it", seed, p)
						}
					}
				}
			}
		}
		for _, d := range ds {
			if err := d.SetSkip(Skip{}); err != nil {
				t.Fatal(err)
			}
		}
		l.settle(ds...)
		check("all wanted again")
		same(t, ds...)
		for _, d := range ds {
			d.Close()
		}
	}
}
