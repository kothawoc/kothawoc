package vp8

import (
	"testing"
	"time"

	"personalsync/screen"
)

// page looks a little like a window with text, moved up by some lines.
func page(w, h, up int) screen.Picture {
	p := screen.Picture{W: w, H: h, Stride: 4*w + 16, Pix: make([]byte, (4*w+16)*h)}
	for y := range h {
		for x := range w {
			c := [3]byte{240, 240, 240}
			line := (y + up) / 8
			if (y+up)%16 < 8 && (x/3*7+line*13+(y+up)%8*x/3)%5 < 2 && x > 20 {
				c = [3]byte{40, 30, 20}
			}
			if x < 20 {
				c = [3]byte{200, 60, 30} // blue
			}
			copy(p.Pix[y*p.Stride+4*x:], c[:])
		}
	}
	return p
}

// off is the mean difference between two pictures.
func off(a, b screen.Picture) float64 {
	n := 0
	for y := range a.H {
		for x := range a.W {
			for i := range 3 {
				d := int(a.Pix[y*a.Stride+4*x+i]) - int(b.Pix[y*b.Stride+4*x+i])
				n += max(d, -d)
			}
		}
	}
	return float64(n) / float64(3*a.W*a.H)
}

func TestThereAndBack(t *testing.T) {
	for _, s := range [][2]int{{640, 480}, {333, 201}, {1, 1}, {17, 2}} {
		e := NewEncoder(1920, 8000)
		d, err := NewDecoder()
		if err != nil {
			t.Fatal(err)
		}
		in := page(s[0], s[1], 0)
		var out screen.Picture
		for i := range 40 {
			b, key, err := e.Encode(in, false, i > 0)
			if err != nil || i == 0 && !key {
				t.Fatal(err, key)
			}
			if len(b) == 0 {
				continue
			}
			if out, err = d.Decode(b); err != nil {
				t.Fatal(err)
			}
			if e.Sharp() {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if out.W != s[0] || out.H != s[1] {
			t.Fatal(out.W, out.H)
		}
		// Thin lines of colour lose some, as there is one colour for four points.
		if x := off(in, out); x > 6 && s[0] > 100 {
			t.Errorf("%v: off by %.1f", s, x)
		}
		if s[0] > 100 {
			if p := out.Pix[out.Stride*50+4*8:]; p[0] < 180 || p[2] > 60 {
				t.Errorf("not blue: %v", p[:3])
			}
		}
		e.Close()
		d.Close()
	}
}

// A screen that changes its size, and one that is larger than what is sent.
func TestSizes(t *testing.T) {
	e := NewEncoder(400, 2000)
	defer e.Close()
	d, _ := NewDecoder()
	defer d.Close()
	for _, s := range [][4]int{{800, 600, 400, 300}, {200, 100, 200, 100}, {1000, 3000, 133, 400}, {4000, 2, 400, 1}} {
		in := page(s[0], s[1], 0)
		b, key, err := e.Encode(in, false, false)
		if err != nil || !key {
			t.Fatal(err, key)
		}
		out, err := d.Decode(b)
		if err != nil || out.W != s[2] || out.H != s[3] {
			t.Error(s, out.W, out.H, err)
		}
	}
}

func TestBad(t *testing.T) {
	e := NewEncoder(1920, 2000)
	defer e.Close()
	for _, p := range []screen.Picture{{}, {W: 10, H: 10, Stride: 40, Pix: make([]byte, 300)}, {W: 20000, H: 1, Stride: 80000, Pix: make([]byte, 80000)}} {
		if _, _, err := e.Encode(p, false, false); err == nil {
			t.Error("taken")
		}
	}
	big := NewEncoder(1<<14, 2000)
	defer big.Close()
	b, _, err := big.Encode(page(8192, 4096, 0), false, false)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := NewDecoder()
	defer d.Close()
	if _, err := d.Decode(b); err == nil {
		t.Error("a giant picture was taken")
	}
}

func FuzzDecode(f *testing.F) {
	e := NewEncoder(1920, 2000)
	defer e.Close()
	for i := range 3 {
		b, _, _ := e.Encode(page(64, 48, i), false, false)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d, _ := NewDecoder()
		defer d.Close()
		for range 2 {
			if p, err := d.Decode(b); err == nil && p.W != 0 && !p.Valid() {
				t.Error("bad picture")
			}
		}
	})
}

func benchmark(b *testing.B, most int) {
	in := []screen.Picture{page(1920, 1080, 0), page(1920, 1080, 3), page(1920, 1080, 6)}
	e := NewEncoder(most, 4000)
	defer e.Close()
	n := 0
	for i := 0; b.Loop(); i++ {
		x, _, err := e.Encode(in[i%3], false, false)
		if err != nil {
			b.Fatal(err)
		}
		n += len(x)
	}
	b.ReportMetric(float64(n)/float64(b.N)/1000, "kB/picture")
}

func BenchmarkEncode(b *testing.B)  { benchmark(b, 1920) }
func BenchmarkSmaller(b *testing.B) { benchmark(b, 1280) }

func BenchmarkDecode(b *testing.B) {
	e := NewEncoder(1920, 4000)
	defer e.Close()
	x, _, _ := e.Encode(page(1920, 1080, 0), true, false)
	d, _ := NewDecoder()
	defer d.Close()
	for b.Loop() {
		d.Decode(x)
	}
}
