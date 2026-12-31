package sound

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func tone(from, n int) []float32 {
	out := make([]float32, 0, n*Channels)
	for i := range n {
		s := float32(0.3 * math.Sin(2*math.Pi*440*float64(from+i)/Rate))
		out = append(out, s, -s)
	}
	return out
}

// loudness of a tone in samples of both channels.
func loudness(s []float32, freq float64) float64 {
	var a, b float64
	for i := 0; i < len(s); i += Channels {
		w := 2 * math.Pi * freq * float64(i/Channels) / Rate
		a += float64(s[i]) * math.Sin(w)
		b += float64(s[i]) * math.Cos(w)
	}
	return 2 * math.Hypot(a, b) / float64(len(s)/Channels)
}

func TestSend(t *testing.T) {
	t.Parallel()
	x, y := net.Pipe()
	var frames atomic.Int64
	record := func(ctx context.Context, take func([]float32)) error {
		for i := range 100 { // 1 s, then silence, then 1 s again
			take(tone(i*500, 500))
			time.Sleep(5 * time.Millisecond)
		}
		take(make([]float32, 3*Rate*Channels))
		frames.Store(1)
		for i := range 100 {
			take(tone(i*500, 500))
			time.Sleep(5 * time.Millisecond)
		}
		return errors.New("unplugged")
	}
	sent := make(chan error, 1)
	go func() { sent <- Send(t.Context(), x, record); x.Close() }()
	var out []float32
	err := Receive(t.Context(), y, func(ctx context.Context, fill func([]float32)) error {
		b := make([]float32, 480*Channels)
		for ctx.Err() == nil {
			fill(b)
			out = append(out, b...)
			time.Sleep(5 * time.Millisecond)
		}
		return nil
	}, 100*time.Millisecond)
	if err != ErrEnded {
		t.Error(err)
	}
	if err := <-sent; err == nil || err.Error() != "unplugged" {
		t.Error(err)
	}
	loud := 0
	for i := 0; i+4800 <= len(out); i += 4800 { // pieces of 50 ms
		if l := loudness(out[i:i+4800], 440); l > 0.25 && l < 0.35 {
			loud++
		}
	}
	if loud < 20 || loud > 45 { // about 2 seconds
		t.Error("loud pieces:", loud, "of", len(out)/4800)
	}
}

// slow is a link that takes nothing for a while.
type slow struct {
	n    atomic.Int64
	stop chan struct{}
}

func (s *slow) Write(b []byte) (int, error) { s.n.Add(1); return len(b), nil }
func (s *slow) Read([]byte) (int, error)    { <-s.stop; return 0, io.EOF }

func TestSlowLink(t *testing.T) {
	s := &slow{stop: make(chan struct{})}
	err := Send(t.Context(), s, func(ctx context.Context, take func([]float32)) error {
		for i := range 400 {
			take(tone(i*frame, frame))
			time.Sleep(time.Millisecond)
		}
		close(s.stop)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != io.EOF {
		t.Error(err)
	}
	if n := s.n.Load(); n < most-25 || n > most+1 {
		t.Error("sent", n, "without an answer")
	}
}

func TestBuffer(t *testing.T) {
	b := newBuffer(100 * time.Millisecond)
	d := samples(100 * time.Millisecond)
	out := make([]float32, d/2)
	b.put(tone(1, d/4))
	if b.fill(out); out[0] != 0 {
		t.Error("began too early")
	}
	b.put(tone(1, d/4))
	if b.fill(out); out[0] == 0 {
		t.Error("did not begin")
	}
	b.fill(out)
	b.fill(out) // too little now
	if b.delay != d*3/2 || !b.waiting {
		t.Error("the delay stays", b.delay)
	}
	b.put(tone(1, 10*d))
	if len(b.q) != b.delay {
		t.Error("falls behind", len(b.q))
	}
	was := b.delay
	b.pause()
	for range 9 {
		b.fill(out)
	}
	if b.delay != was {
		t.Error("silence counted as missing")
	}
}
