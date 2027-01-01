package screen_test

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"kothawoc/screen"
	"kothawoc/screen/vp8"
)

// slow carries what is written at so many bytes per second, after a delay. Like Tor,
// it takes some more than it has passed on.
type slow struct {
	net.Conn
	mu    sync.Mutex
	rate  float64
	delay time.Duration
	q     chan parcel
	free  time.Time
}

type parcel struct {
	b  []byte
	at time.Time
}

func newSlow(c net.Conn, rate float64, delay time.Duration) *slow {
	s := &slow{Conn: c, rate: rate, delay: delay, q: make(chan parcel, 10000)}
	go func() {
		for p := range s.q {
			time.Sleep(time.Until(p.at))
			if _, err := c.Write(p.b); err != nil {
				return
			}
		}
	}()
	return s
}

func (s *slow) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.free.Before(now) {
		s.free = now
	}
	s.free = s.free.Add(time.Duration(float64(len(b)) / s.rate * float64(time.Second)))
	select {
	case s.q <- parcel{append([]byte(nil), b...), s.free.Add(s.delay)}:
	default:
		return 0, errors.New("full")
	}
	return len(b), nil
}

// film shows moving lines, with the time in it as a row of black and white squares,
// so that one can see how old a picture is. still ends the movement.
type film struct {
	p     screen.Picture
	start time.Time
	still time.Duration
	done  chan struct{}
}

func newFilm(still time.Duration) *film {
	return &film{p: screen.Picture{W: 1280, H: 720, Stride: 5120, Pix: make([]byte, 5120*720)}, start: time.Now(), still: still, done: make(chan struct{})}
}

func (f *film) Grab() (screen.Picture, bool, error) {
	ms := min(time.Since(f.start), f.still).Milliseconds()
	changed := true
	for y := range 720 {
		for x := range 1280 {
			c := byte(230)
			if y < 32 {
				if x < 32*16 && ms>>(x/32)&1 == 0 {
					c = 0
				}
			} else if y < 400 && (y+int(ms/40))%16 < 8 && (x/3*7+(y+int(ms/40))/16*13)%5 < 2 {
				c = 30
			}
			i := y*5120 + 4*x
			f.p.Pix[i], f.p.Pix[i+1], f.p.Pix[i+2] = c, c, c
		}
	}
	return f.p, changed && time.Since(f.start) < f.still+100*time.Millisecond, nil
}
func (f *film) Done() <-chan struct{} { return f.done }
func (f *film) Close() error          { return nil }

func stamp(p screen.Picture) (ms int64) {
	for i := range 16 {
		if p.Pix[16*p.Stride+4*(32*i+16)] > 128 {
			ms |= 1 << i
		}
	}
	return ms
}

func run(t *testing.T, rate float64, delay, long time.Duration) (shown int, late time.Duration, bytes *counter) {
	a, b := net.Pipe()
	f := newFilm(time.Hour)
	ctx, cancel := context.WithTimeout(t.Context(), long)
	defer cancel()
	e := vp8.NewEncoder(1920, 1000)
	defer e.Close()
	d, _ := vp8.NewDecoder()
	defer d.Close()
	bytes = &counter{Conn: b}
	over := make(chan error)
	go func() { over <- screen.Send(ctx, newSlow(a, rate, delay), f, e) }()
	var sum time.Duration
	err := screen.Receive(ctx, newSlow(bytes, 1e6, delay), d, func(p screen.Picture) {
		if time.Since(f.start) > long/2 { // when it has settled
			shown++
			sum += time.Since(f.start) - time.Duration(stamp(p))*time.Millisecond
		}
	})
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, io.EOF) {
		t.Error(err)
	}
	<-over
	if shown == 0 {
		t.Fatal("nothing shown")
	}
	return shown, sum / time.Duration(shown), bytes
}

type counter struct {
	net.Conn
	n     int
	sizes []int // of pieces; whole pictures are negative
}

func (c *counter) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.n += n
	if n == 9 && len(b) == 9 { // a header
		x := int(binary.BigEndian.Uint32(b))
		if b[8]&1 != 0 {
			x = -x
		}
		c.sizes = append(c.sizes, x)
	}
	return n, err
}

// On a slow connection, pictures are fewer and coarser, but do not get old.
func TestPace(t *testing.T) {
	for _, x := range []struct {
		name  string
		rate  float64
		delay time.Duration
		least int // pictures a second
		late  time.Duration
	}{
		{"network", 10e6, time.Millisecond, 10, 200 * time.Millisecond},
		{"Tor", 60e3, 250 * time.Millisecond, 3, 900 * time.Millisecond},
		{"slow Tor", 20e3, 500 * time.Millisecond, 0, 4 * time.Second}, // it must go on, not more
	} {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			const long = 16 * time.Second
			n, late, b := run(t, x.rate, x.delay, long)
			t.Logf("%.1f pictures a second, %v old, %.0f kB/s", float64(n)/long.Seconds()*2, late.Round(time.Millisecond), float64(b.n)/long.Seconds()/1000)
			t.Log("pieces", b.sizes[max(0, len(b.sizes)-30):])
			if n < x.least*int(long.Seconds())/2 || late > x.late {
				if os.Getenv("CI") != "" { // a small computer that others use as well
					t.Skip("slower than it should be")
				}
				t.Error("not good enough")
			}
		})
	}
}

// When nothing moves, nothing is sent once the picture is good.
func TestStill(t *testing.T) {
	a, b := net.Pipe()
	f := newFilm(500 * time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	e := vp8.NewEncoder(1920, 1000)
	defer e.Close()
	d, _ := vp8.NewDecoder()
	defer d.Close()
	go screen.Send(ctx, a, f, e)
	var last time.Time
	var p screen.Picture
	screen.Receive(ctx, b, d, func(x screen.Picture) { last, p = time.Now(), x })
	if s := last.Sub(f.start); s > 6*time.Second {
		t.Error("still sent after", s)
	}
	if x := p.Pix[600*p.Stride+4*600]; x < 224 || x > 236 {
		t.Error("not sharp", x)
	}
	if stamp(p) != 500 {
		t.Error("not the last one:", stamp(p))
	}
}

func TestStreamEnds(t *testing.T) {
	for _, say := range []string{"\x00\x00\x00\x00\x00\x00\x00\x01\x00", "\xff\x00\x00\x00\x00\x00\x00\x01\x00", "\x00"} {
		a, b := net.Pipe()
		d, _ := vp8.NewDecoder()
		go func() { a.Write([]byte(say)); a.Close() }()
		if err := screen.Receive(t.Context(), b, d, func(screen.Picture) { t.Error("shown") }); err == nil {
			t.Error("no error")
		}
		d.Close()
	}
	// An answer to nothing, the other side gone, and the desktop ending it.
	for i := range 3 {
		a, b := net.Pipe()
		e := vp8.NewEncoder(640, 1000)
		f := newFilm(time.Hour)
		switch i {
		case 0:
			go b.Write([]byte{0, 0, 9, 9, 0})
			go io.Copy(io.Discard, b)
		case 1:
			b.Close()
		case 2:
			close(f.done)
		}
		over := make(chan error, 1)
		go func() { over <- screen.Send(t.Context(), a, f, e) }()
		select {
		case err := <-over:
			if err == nil {
				t.Error("no error")
			}
		case <-time.After(5 * time.Second):
			t.Error("goes on", i)
		}
		e.Close()
	}
}
