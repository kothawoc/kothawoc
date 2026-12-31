package filesync

import (
	"math/rand/v2"
	"testing"
	"time"

	"personalsync/delta"
	"personalsync/link"
)

func text(seed uint64, n int) string {
	r, b := rand.New(rand.NewPCG(seed, 1)), make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return string(b)
}

func TestOnlyChanges(t *testing.T) {
	a, b := start(t, 1, t.TempDir()), start(t, 2, t.TempDir())
	a.connect(b)
	wait := func(want string) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); b.tree()["big"] != want; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("not synced")
			}
		}
	}
	big := text(1, 5_000_000)
	a.write("big", big)
	wait(big)
	if n := b.sync.fetched.Load(); n != 0 {
		t.Error("there was nothing to compare with", n)
	}
	big = big[:2_000_000] + "some more" + big[2_000_000:]
	a.write("big", big)
	wait(big)
	n := b.sync.fetched.Load()
	if n == 0 || n > 50_000 {
		t.Error("fetched", n)
	}

	// With an older version of the program at the other end.
	delete(a.node.Services, deltaService)
	for _, l := range a.node.Links() {
		l.Close()
	}
	for len(b.node.Links()) > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	a.connect(b)
	big = "x" + big
	a.write("big", big)
	wait(big)
	if b.sync.fetched.Load() != n {
		t.Error("a delta from nowhere")
	}
}

// If the result is wrong, all of it is fetched.
func TestWrongDelta(t *testing.T) {
	a, b := start(t, 1, t.TempDir()), start(t, 2, t.TempDir())
	a.node.Services[deltaService] = func(_ *link.Link, ch link.Channel, _ []byte) {
		ch.Write([]byte{contentFollows})
		delta.Receive(ch)
		ch.Write([]byte{'b', 3, 'b', 'a', 'd', 'e'})
	}
	a.connect(b)
	big := text(1, 1_000_000)
	for _, s := range []string{big, big + "end"} {
		a.write("big", s)
		for end := time.Now().Add(20 * time.Second); b.tree()["big"] != s; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("not synced")
			}
		}
	}
	if b.sync.fetched.Load() == 0 {
		t.Error("not tried")
	}
}
