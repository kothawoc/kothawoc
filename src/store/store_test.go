package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/pim"
)

type dev struct {
	*Store
	t       *testing.T
	profile string
	cursors map[*dev]Cursor
	disk    disk.FS // the synced folder, as another program sees it
}

func newDev(t *testing.T, n byte) *dev {
	t.Helper()
	d := &dev{t: t, profile: t.TempDir(), cursors: map[*dev]Cursor{}}
	d.open(n)
	t.Cleanup(func() { d.Store.Close() })
	return d
}

func (d *dev) open(n byte) {
	d.t.Helper()
	options := Options{Disk: testDisk, Lines: testLines, Merge: pim.Merger{}}
	s, err := Open(d.profile, identity.ID{n}, options)
	if err != nil {
		d.t.Fatal(err)
	}
	d.Store = s
	if d.disk != nil {
		d.disk.Close()
	}
	if d.disk, err = testDisk(filepath.Join(d.profile, "self")); err != nil {
		d.t.Fatal(err)
	}
}

func (d *dev) indexPath() string { return filepath.Join(d.profile, "sync", indexFile) }

func (d *dev) file(p string) string { return d.disk.Real(p) }

func (d *dev) write(p, content string) {
	d.t.Helper()
	d.disk.MkdirAll(path.Dir(p))
	f, err := d.disk.Create(p)
	if err == nil {
		_, err = f.Write([]byte(content))
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		d.t.Fatal(err)
	}
}

func (d *dev) scan() {
	d.t.Helper()
	if err := d.Scan(d.t.Context()); err != nil {
		d.t.Fatal(err)
	}
}

func (d *dev) edit(p, content string) { d.t.Helper(); d.write(p, content); d.scan() }

func (d *dev) del(p string) {
	d.t.Helper()
	if err := d.disk.Remove(p); err != nil {
		d.t.Fatal(err)
	}
	d.scan()
}

// tree returns every file and its content, not counting internal ones.
func (d *dev) tree() map[string]string {
	d.t.Helper()
	out := map[string]string{}
	var look func(dir string)
	look = func(dir string) {
		list, err := d.disk.ReadDir(dir)
		if err != nil {
			d.t.Fatal(err)
		}
		for _, e := range list {
			switch p := path.Join(dir, e.Name()); {
			case p == internal:
			case e.IsDir():
				look(p)
			default:
				b, err := disk.ReadFile(d.disk, p)
				if err != nil {
					d.t.Fatal(err)
				}
				out[p] = string(b)
			}
		}
	}
	look(".")
	return out
}

func fetchFrom(src *dev) Fetch {
	return func(_ context.Context, r Record, from int64) (io.ReadCloser, error) {
		f, err := src.OpenContent(r.Path, r.Hash)
		if err == nil && from > 0 {
			_, err = io.CopyN(io.Discard, f, from)
		}
		return f, err
	}
}

// pull brings d up to date with src. A non-nil rng shuffles what arrives.
func (d *dev) pull(src *dev, rng *rand.Rand) {
	d.t.Helper()
	epoch, list := src.Since(d.cursors[src])
	if len(list) == 0 {
		return
	}
	last := list[len(list)-1].Seq
	if rng != nil {
		rng.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
	}
	for _, c := range list {
		if _, err := d.Apply(d.t.Context(), c.Record, fetchFrom(src)); err != nil && !errors.Is(err, ErrGone) {
			d.t.Fatal(err)
		}
	}
	d.cursors[src] = Cursor{epoch, last}
}

// settleAll syncs until nothing changes.
func settleAll(t *testing.T, ds ...*dev) {
	t.Helper()
	for range 20 {
		var before, after uint64
		for _, d := range ds {
			d.scan()
			before += d.seq
		}
		for _, d := range ds {
			for _, e := range ds {
				if d != e {
					d.pull(e, nil)
				}
			}
		}
		for _, d := range ds {
			after += d.seq
		}
		if before == after {
			return
		}
	}
	t.Fatal("devices keep changing and never settle")
}

func same(t *testing.T, ds ...*dev) map[string]string {
	t.Helper()
	want := ds[0].tree()
	for i, d := range ds[1:] {
		if got := d.tree(); !maps.Equal(got, want) {
			t.Fatalf("device %d differs:\n got %v\nwant %v", i+1, got, want)
		}
	}
	return want
}

func expect(t *testing.T, d *dev, want map[string]string) {
	t.Helper()
	if got := d.tree(); !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestNewChangedDeleted(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("x/one.txt", "1")
	a.edit("two.txt", "2")
	settleAll(t, a, b)
	expect(t, b, map[string]string{"x/one.txt": "1", "two.txt": "2"})
	b.edit("x/one.txt", "changed")
	a.del("two.txt")
	settleAll(t, a, b)
	expect(t, a, map[string]string{"x/one.txt": "changed"})
	expect(t, b, map[string]string{"x/one.txt": "changed"})
	a.del("x/one.txt")
	settleAll(t, a, b)
	if _, err := os.Stat(b.file("x")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("empty folder was left behind")
	}
	// Making a deleted file again must work.
	b.edit("two.txt", "back")
	settleAll(t, a, b)
	expect(t, a, map[string]string{"two.txt": "back"})
}

func TestSeparateEditsKeepBoth(t *testing.T) {
	a, b, c := newDev(t, 1), newDev(t, 2), newDev(t, 3)
	a.edit("ev.ics", "base")
	settleAll(t, a, b, c)
	a.edit("ev.ics", "from a")
	time.Sleep(5 * time.Millisecond)
	b.edit("ev.ics", "from b, later")
	// c finds the conflict too, and must not add a third copy.
	c.pull(a, nil)
	c.pull(b, nil)
	settleAll(t, a, b, c)
	got := same(t, a, b, c)
	if got["ev.ics"] != "from b, later" || len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	for p, s := range got {
		if p != "ev.ics" && (s != "from a" || !strings.HasPrefix(p, ".conflicts/ev (") || !strings.HasSuffix(p, ".ics")) {
			t.Errorf("unexpected conflict copy %q: %q", p, s)
		}
	}
}

func TestSameEditIsNotAConflict(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("n", "same")
	b.edit("n", "same")
	settleAll(t, a, b)
	if got := same(t, a, b); len(got) != 1 {
		t.Fatalf("got %v", got)
	}
}

func TestEditBeatsDelete(t *testing.T) {
	for _, deleteFirst := range []bool{true, false} {
		a, b := newDev(t, 1), newDev(t, 2)
		a.edit("n", "base")
		settleAll(t, a, b)
		if deleteFirst {
			a.del("n")
			b.edit("n", "edited")
		} else {
			b.edit("n", "edited")
			a.del("n")
		}
		settleAll(t, a, b)
		if got := same(t, a, b); got["n"] != "edited" {
			t.Fatalf("got %v", got)
		}
	}
}

// A change made on this device since the last scan must not be overwritten.
func TestUnscannedEditSurvives(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("n", "base")
	settleAll(t, a, b)
	a.edit("n", "from a")
	b.write("n", "b, not scanned")
	b.pull(a, nil)
	settleAll(t, a, b)
	got := slices.Sorted(maps.Values(same(t, a, b)))
	if !slices.Equal(got, []string{"b, not scanned", "from a"}) {
		t.Fatalf("got %v", got)
	}
}

// A device whose clock is wrong must not undo changes that follow its own.
func TestWrongClocks(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.now = func() time.Time { return time.Now().AddDate(50, 0, 0) }
	b.now = func() time.Time { return time.Now().AddDate(-20, 0, 0) }
	a.write("n", "from the future")
	future := a.now()
	os.Chtimes(a.file("n"), future, future)
	a.scan()
	settleAll(t, a, b)
	b.edit("n", "newer edit")
	settleAll(t, a, b)
	if got := same(t, a, b); got["n"] != "newer edit" || len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	b.del("n")
	settleAll(t, a, b)
	if got := same(t, a, b); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestMissingFolderIsNotDeletion(t *testing.T) {
	a := newDev(t, 1)
	a.edit("n", "x")
	self := a.file("")
	os.Rename(self, self+".away")
	if err := a.Scan(t.Context()); !errors.Is(err, ErrFolderMissing) {
		t.Fatalf("got %v", err)
	}
	os.Mkdir(self, 0o700) // an empty mount point
	if err := a.Scan(t.Context()); !errors.Is(err, ErrFolderMissing) {
		t.Fatalf("got %v", err)
	}
	a.Close()
	if _, err := Open(a.profile, identity.ID{1}, Options{Disk: testDisk, Lines: testLines}); !errors.Is(err, ErrFolderMissing) {
		t.Fatalf("got %v", err)
	}
	os.Remove(self)
	os.Rename(self+".away", self)
	a.open(1)
	a.scan()
	if a.index["n"].Deleted {
		t.Fatal("file was recorded as deleted")
	}
}

func TestUnreadableFolderIsNotDeletion(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read everything")
	}
	a := newDev(t, 1)
	a.edit("d/n", "x")
	os.Chmod(a.file("d"), 0)
	err := a.Scan(t.Context())
	os.Chmod(a.file("d"), 0o700)
	if a.index["d/n"].Deleted {
		t.Fatalf("file was recorded as deleted (scan said %v)", err)
	}
}

func TestFileBecomesFolder(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("n", "file")
	settleAll(t, a, b)
	os.Remove(a.file("n"))
	a.edit("n/inside", "x")
	settleAll(t, a, b)
	expect(t, b, map[string]string{"n/inside": "x"})
	os.RemoveAll(b.file("n"))
	b.edit("n", "file again")
	settleAll(t, a, b)
	expect(t, a, map[string]string{"n": "file again"})
	expect(t, b, map[string]string{"n": "file again"})
}

func TestFileAndFolderMadeSeparately(t *testing.T) {
	a, b, c := newDev(t, 1), newDev(t, 2), newDev(t, 3)
	a.edit("n", "file")
	b.edit("n/inside", "x")
	c.pull(a, nil)
	c.pull(b, nil)
	settleAll(t, a, b, c)
	got := same(t, a, b, c)
	if got["n/inside"] != "x" || !slices.Contains(slices.Collect(maps.Values(got)), "file") {
		t.Fatalf("lost something: %v", got)
	}
}

func TestFileArrivesWhereUnscannedFolderIs(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("n", "file")
	b.write("n/deep/inside", "x")
	b.pull(a, nil)
	settleAll(t, a, b)
	got := same(t, a, b)
	if got["n/deep/inside"] != "x" || !slices.Contains(slices.Collect(maps.Values(got)), "file") {
		t.Fatalf("lost something: %v", got)
	}
	b.disk.MkdirAll("empty/deeper")
	a.edit("empty", "now a file")
	settleAll(t, a, b)
	if got := same(t, a, b); got["empty"] != "now a file" {
		t.Fatalf("got %v", got)
	}
}

// Stopping after a file is written but before the index is must do no harm.
func TestInterruptedApply(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("n", "old")
	settleAll(t, a, b)
	a.edit("n", "new")
	index, _ := os.ReadFile(b.indexPath())
	b.pull(a, nil)
	b.Close()
	os.WriteFile(b.indexPath(), index, 0o600) // as it was before
	os.WriteFile(filepath.Join(b.file(tmpDir), "junk"), []byte("part"), 0o600)
	b.open(2)
	b.cursors = map[*dev]Cursor{}
	b.scan()
	settleAll(t, a, b)
	if got := same(t, a, b); len(got) != 1 || got["n"] != "new" {
		t.Fatalf("got %v", got)
	}
	if left, _ := os.ReadDir(b.file(tmpDir)); len(left) != 0 {
		t.Error("temporary files were left")
	}
}

// stopHalfway reopens d as if it had been killed after the last file was put in
// place and before that was recorded.
func stopHalfway(t *testing.T, d *dev, n byte) {
	t.Helper()
	d.Close()
	all, err := os.ReadFile(d.indexPath())
	if err != nil {
		t.Fatal(err)
	}
	b, i, found := all, 0, 0
	for l := range bytes.Lines(all) {
		i += len(l)
		if plain, err := testLines.Open(bytes.TrimSuffix(l, []byte("\n"))); err == nil && bytes.HasPrefix(plain, []byte(`{"next":`)) {
			found = i
		}
	}
	if i = found; i == 0 {
		t.Fatal("nothing was announced")
	}
	if err := os.WriteFile(d.indexPath(), b[:i], 0o600); err != nil {
		t.Fatal(err)
	}
	d.open(n)
	d.cursors = map[*dev]Cursor{}
}

func TestStoppedBeforeRecording(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("n", "one")
	settleAll(t, a, b)

	// What b got from a must not become b's own change. a has a newer one, with
	// a clock that is behind.
	a.edit("n", "two")
	b.pull(a, nil)
	stopHalfway(t, b, 2)
	b.scan()
	if r, _ := b.Stat("n"); r.By != (identity.ID{1}) || len(r.Version) != 1 {
		t.Errorf("record is %+v", r)
	}
	a.edit("n", "three")
	settleAll(t, a, b)
	if got := same(t, a, b); len(got) != 1 || got["n"] != "three" {
		t.Errorf("got %v", got)
	}

	if _, err := b.Import("i", []byte("x"), time.UnixMilli(1e12)); err != nil {
		t.Fatal(err)
	}
	stopHalfway(t, b, 2)
	b.scan()
	if r, _ := b.Stat("i"); !r.Imported() {
		t.Errorf("import is %+v", r)
	}

	// Edited by the user while it was stopped: that is a change.
	b.Write("n", []byte("four"), nil)
	b.Close()
	b.write("n", "five")
	b.open(2)
	stop, _ := b.Stat("n")
	b.scan()
	if r, _ := b.Stat("n"); r.Hash == stop.Hash {
		t.Error("missed an edit")
	}
}

func TestDamagedAndLostIndex(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("n", "one")
	a.edit("n", "two")
	b.edit("m", "m")
	settleAll(t, a, b)
	epoch := a.epoch

	reopen := func(change func([]byte) []byte) {
		a.Close()
		data, _ := os.ReadFile(a.indexPath())
		if data = change(data); data == nil {
			os.Remove(a.indexPath())
		} else {
			os.WriteFile(a.indexPath(), data, 0o600)
		}
		a.open(1)
	}
	reopen(func(b []byte) []byte { return b })
	if a.epoch != epoch {
		t.Error("epoch changed after a clean stop")
	}
	reopen(func(b []byte) []byte { return b[:len(b)-25] })
	if a.epoch == epoch {
		t.Error("epoch must change when the end of the index was lost")
	}
	settleAll(t, a, b)
	expect(t, a, map[string]string{"n": "two", "m": "m"})

	reopen(func([]byte) []byte { return nil })
	a.write("n", "edited while the index was lost")
	a.scan()
	settleAll(t, a, b)
	if got := same(t, a, b); got["n"] != "edited while the index was lost" || got["m"] != "m" {
		t.Fatalf("got %v", got)
	}
}

func TestRejectsDangerousRecords(t *testing.T) {
	a := newDev(t, 1)
	for _, p := range []string{"", ".", "..", "../x", "/etc/x", "a/../../x", "a//b", "./a", "a/", ".sync/tmp/x", ".SYNC/x",
		"a\\b", "a\nb", "a\x00b", "\xff", strings.Repeat("x", 300), strings.Repeat("a/", 600) + "a"} {
		r := Record{Path: p, Version: Version{identity.ID{2}: 1}}
		if _, err := a.Apply(t.Context(), r, nil); err == nil {
			t.Errorf("accepted path %q", p)
		}
	}
	// A symbolic link must not lead writes out of the folder.
	outside := t.TempDir()
	os.Symlink(outside, a.file("link"))
	b := newDev(t, 2)
	b.edit("link/x", "escaped")
	_, list := b.Since(Cursor{})
	for _, c := range list {
		a.Apply(t.Context(), c.Record, fetchFrom(b))
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Fatal("wrote outside the folder")
	}
}

func TestWrongContentIsNotInstalled(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("n", "right")
	_, list := a.Since(Cursor{})
	for _, bad := range []string{"wrong", "", "right and more"} {
		_, err := b.Apply(t.Context(), list[0].Record, func(context.Context, Record, int64) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(bad)), nil
		})
		if !errors.Is(err, ErrMismatch) {
			t.Errorf("%q: got %v", bad, err)
		}
	}
	expect(t, b, map[string]string{})
}

// TestRandomHistories makes random changes on three devices with wrong clocks,
// syncing at random and out of order. Afterwards the devices must agree, and
// any content must still exist unless someone who had it replaced it.
func TestRandomHistories(t *testing.T) {
	rounds := 150
	if n, err := strconv.Atoi(os.Getenv("STORE_ROUNDS")); err == nil {
		rounds = n
	}
	if testing.Short() {
		rounds = 20
	}
	for seed := range rounds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewPCG(uint64(seed), 7))
			ds := []*dev{newDev(t, 1), newDev(t, 2), newDev(t, 3)}
			skew := map[*dev]time.Duration{}
			for _, d := range ds {
				skew[d] = time.Duration(rng.Int64N(int64(48*time.Hour))) - 24*time.Hour
				d.now = func() time.Time { return time.Now().Add(skew[d]) }
			}
			paths := []string{"a", "b.txt", "d/x", "d/y", "d"}
			written, replaced := map[string]bool{}, map[string]bool{}
			for step := range 40 {
				d := ds[rng.IntN(3)]
				p := paths[rng.IntN(len(paths))]
				old, err := disk.ReadFile(d.disk, p)
				exists := err == nil
				switch k := rng.IntN(10); {
				case k < 4:
					if st, err := os.Stat(d.file(p)); err == nil && st.IsDir() {
						continue
					}
					if st, err := os.Stat(filepath.Dir(d.file(p))); err == nil && !st.IsDir() {
						continue
					}
					content := fmt.Sprintf("seed %d step %d", seed, step)
					d.write(p, content)
					when := d.now()
					os.Chtimes(d.file(p), when, when)
					written[content] = true
					if exists {
						replaced[string(old)] = true
					}
				case k < 5:
					if exists {
						d.disk.Remove(p)
						replaced[string(old)] = true
					}
				case k < 7:
					d.scan()
				default:
					src := ds[rng.IntN(3)]
					if src != d {
						d.pull(src, rng)
					}
				}
			}
			settleAll(t, ds...)
			left := map[string]bool{}
			for _, c := range same(t, ds...) {
				left[c] = true
			}
			for c := range written {
				if !left[c] && !replaced[c] {
					t.Errorf("lost %q", c)
				}
			}
			for _, d := range ds[1:] {
				for p, e := range d.index {
					if q := ds[0].index[p]; q == nil || !q.Record.equal(e.Record) {
						t.Errorf("records differ for %q", p)
					}
				}
			}
		})
	}
}
