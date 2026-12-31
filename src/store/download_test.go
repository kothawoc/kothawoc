package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
	"time"
)

// parts counts what is in the temporary folder.
func (d *dev) parts() int {
	list, err := os.ReadDir(d.file(tmpDir))
	if err != nil {
		d.t.Fatal(err)
	}
	return len(list)
}

// some sends n bytes and then breaks. It notes where the request began.
func some(src *dev, n int64, begin *int64) Fetch {
	return func(ctx context.Context, r Record, from int64) (io.ReadCloser, error) {
		*begin = from
		f, err := fetchFrom(src)(ctx, r, from)
		if err != nil {
			return nil, err
		}
		return struct {
			io.Reader
			io.Closer
		}{io.MultiReader(io.LimitReader(f, n), iotest.ErrReader(errors.New("link broke"))), f}, nil
	}
}

func TestDownloadGoesOn(t *testing.T) {
	a, b := newDev(t, 1), newDev(t, 2)
	big := make([]byte, 5<<20+123)
	for i := range big {
		big[i] = byte(rand.Uint32())
	}
	a.edit("big", string(big))
	record := func() Record { _, l := a.Since(Cursor{}); return l[len(l)-1].Record }
	r := record()
	from := int64(-1)
	try := func(r Record, n int64) error {
		_, err := b.Apply(t.Context(), r, some(a, n, &from))
		return err
	}
	const near = 64 << 10 // encrypted files lose up to one piece
	is := func(what string, want int64) {
		t.Helper()
		if from > want || from < want-near {
			t.Fatalf("%s: went on from %d, not %d", what, from, want)
		}
	}
	if try(r, 1<<20+5) == nil {
		t.Fatal("no error")
	}
	is("first", 0)
	try(r, 1<<20)
	is("second", 1<<20+5)
	at := from + 1<<20

	// The program is stopped, and the end of the file was not written well.
	b.Close()
	b.open(2)
	list, _ := os.ReadDir(b.file(tmpDir))
	if len(list) != 1 {
		t.Fatal(list)
	}
	part := filepath.Join(b.file(tmpDir), list[0].Name())
	st, _ := os.Stat(part)
	os.Truncate(part, st.Size()-10)
	try(r, 1000)
	is("after a restart", at-10)

	// Two at once must not write to one file.
	inside := false
	_, err := b.Apply(t.Context(), r, func(ctx context.Context, r Record, n int64) (io.ReadCloser, error) {
		inside = true
		if err := try(r, 10); err == nil || from != 0 {
			t.Errorf("%v, from %d", err, from)
		}
		return fetchFrom(a)(ctx, r, n)
	})
	if err != nil || !inside {
		t.Fatal(err)
	}
	if got := b.tree()["big"]; got != string(big) || b.parts() != 0 {
		t.Fatalf("%d bytes, %d parts", len(got), b.parts())
	}

	// A damaged start is found out, and the next attempt is a new one.
	big[0]++
	a.edit("big", string(big))
	r = record()
	try(r, 2<<20)
	list, _ = os.ReadDir(b.file(tmpDir))
	part = filepath.Join(b.file(tmpDir), list[0].Name())
	raw, _ := os.ReadFile(part)
	raw[1<<20]++
	os.WriteFile(part, raw, 0o600)
	if _, err := b.Apply(t.Context(), r, fetchFrom(a)); err != nil {
		if !errors.Is(err, ErrMismatch) || b.parts() != 0 {
			t.Fatal(err)
		}
		if _, err := b.Apply(t.Context(), r, fetchFrom(a)); err != nil {
			t.Fatal(err)
		}
	}
	if b.tree()["big"] != string(big) {
		t.Fatal("damaged")
	}

	// What is no use any more goes.
	big[1]++
	a.edit("big", string(big))
	old := record()
	try(old, 2<<20)
	big[2]++
	a.edit("big", string(big))
	try(record(), 2<<20)
	is("other content", 0)
	if n := b.parts(); n != 1 {
		t.Errorf("%d parts", n)
	}
	try(old, 100) // makes one before it hears that it is gone
	if n := b.parts(); n != 0 {
		t.Errorf("%d parts", n)
	}
	try(record(), 2<<20)
	list, _ = os.ReadDir(b.file(tmpDir))
	past := time.Now().Add(-8 * 24 * time.Hour)
	os.Chtimes(filepath.Join(b.file(tmpDir), list[0].Name()), past, past)
	b.Close()
	b.open(2)
	if n := b.parts(); n != 0 {
		t.Errorf("%d old parts", n)
	}
	if _, err := b.Apply(t.Context(), record(), fetchFrom(a)); err != nil || !bytes.Equal([]byte(b.tree()["big"]), big) {
		t.Fatal(err)
	}
}
