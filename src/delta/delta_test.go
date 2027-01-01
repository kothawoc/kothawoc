package delta

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"slices"
	"testing"
	"testing/iotest"
)

func noise(r *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func through(t *testing.T, old, new []byte) (size int) {
	t.Helper()
	s, err := Sign(bytes.NewReader(old), int64(len(old)))
	if err != nil {
		t.Fatal(err)
	}
	var sig, d bytes.Buffer
	if err := s.Send(&sig); err != nil {
		t.Fatal(err)
	}
	got, err := Receive(&sig)
	if err != nil {
		t.Fatal(err)
	}
	if err := Diff(iotest.HalfReader(bytes.NewReader(new)), got, &d); err != nil {
		t.Fatal(err)
	}
	size = d.Len()
	cut := bytes.Clone(d.Bytes()[:size-1])
	out, err := io.ReadAll(Patch(bytes.NewReader(old), s, &d))
	if err != nil || !bytes.Equal(out, new) {
		t.Fatalf("%d bytes, not %d: %v", len(out), len(new), err)
	}
	if _, err := io.ReadAll(Patch(bytes.NewReader(old), s, bytes.NewReader(cut))); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("incomplete:", err)
	}
	return size
}

func TestDelta(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	old := noise(r, 3_000_000)
	changed := bytes.Clone(old)
	changed[1_500_000]++
	zeros := make([]byte, 2_000_000)
	for _, x := range []struct {
		name     string
		old, new []byte
		most     int
	}{
		{"same", old, old, 100},
		{"one byte", old, changed, 10_000},
		{"put in at the front", old, append([]byte("hello"), old...), 200},
		{"put in", old, slices.Concat(old[:777_777], noise(r, 100), old[777_777:]), 10_000},
		{"taken out", old, slices.Concat(old[:777_777], old[999_999:]), 10_000},
		{"longer", old, slices.Concat(old, noise(r, 5000)), 15_000},
		{"shorter", old, old[:1_234_567], 10_000},
		{"moved", old, slices.Concat(old[2_000_000:], old[:2_000_000]), 20_000},
		{"nothing", old, nil, 1},
		{"from nothing", nil, old, 3_001_000},
		{"zeros", zeros, zeros[:1_900_000], 10_000},
		{"other", old, noise(r, 1_000_000), 1_000_200},
		{"tiny", []byte("abc"), []byte("xabc"), 10},
	} {
		if n := through(t, x.old, x.new); n > x.most {
			t.Errorf("%s: %d bytes", x.name, n)
		}
	}
	for range 60 { // anything
		old, new := noise(r, r.IntN(60_000)), []byte(nil)
		for range r.IntN(6) {
			if r.IntN(3) == 0 || len(old) == 0 {
				new = append(new, noise(r, r.IntN(9000))...)
			} else {
				i := r.IntN(len(old))
				new = append(new, old[i:i+r.IntN(len(old)-i+1)]...)
			}
		}
		through(t, old, new)
	}
}

func TestBadDelta(t *testing.T) {
	s, _ := Sign(bytes.NewReader(make([]byte, 10_000)), 10_000)
	for _, b := range []string{"", "x", "c", "c\x01", "c\x01\x09", "c\xff\xff\xff\xff\xff\xff\xff\xff\xff\x01\x01", "b\x05ab", "c\x00\x01"} {
		if _, err := io.ReadAll(Patch(bytes.NewReader(make([]byte, 10_000)), s, bytes.NewReader([]byte(b)))); err == nil {
			t.Errorf("%q", b)
		}
	}
	for _, b := range [][]byte{nil, make([]byte, 12), {0, 0, 16, 0, 0, 0, 0, 0, 0, 0, 255, 255}, {0, 0, 16, 0, 255, 0, 0, 0, 0, 0, 0, 1}} {
		if _, err := Receive(bytes.NewReader(b)); err == nil {
			t.Error(b)
		}
	}
}

func BenchmarkDiff(b *testing.B) {
	r := rand.New(rand.NewPCG(1, 2))
	old, other := noise(r, 32<<20), noise(r, 32<<20)
	s, _ := Sign(bytes.NewReader(old), int64(len(old)))
	b.SetBytes(int64(len(old)))
	for b.Loop() {
		Diff(bytes.NewReader(other), s, io.Discard)
	}
}

// Neither end trusts what the other sends.
func FuzzReceive(f *testing.F) {
	old, changed := bytes.Repeat([]byte("0123456789abcdef"), 1000), bytes.Repeat([]byte("0123456789abcdeX"), 1000)
	s, err := Sign(bytes.NewReader(old), int64(len(old)))
	if err != nil {
		f.Fatal(err)
	}
	var sig, diff bytes.Buffer
	s.Send(&sig)
	Diff(bytes.NewReader(append(old[:9000:9000], changed...)), s, &diff)
	f.Add(sig.Bytes(), diff.Bytes())
	f.Fuzz(func(t *testing.T, sig, diff []byte) {
		if other, err := Receive(bytes.NewReader(sig)); err == nil {
			Diff(bytes.NewReader(old), other, io.Discard)
		}
		io.Copy(io.Discard, io.LimitReader(Patch(bytes.NewReader(old), s, bytes.NewReader(diff)), 1<<20))
	})
}
