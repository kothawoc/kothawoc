package sound

import (
	"context"
	"encoding/binary"
	"io"
	"testing"
	"time"
)

// simulate sends for some seconds over a link that carries so many bits per
// second, and tells the share that had to be left out in the second half.
func simulate(p *pace, carries, seconds int) (lost float64) {
	var line []int // packets on their way, in bits
	room, all := 0, 0
	for i := range seconds * 50 {
		room += carries / 50
		for len(line) > 0 && line[0] <= room {
			room -= line[0]
			line = line[1:]
		}
		if len(line) == 0 {
			room = 0
		}
		rate, _ := p.next(len(line) >= many)
		if i >= seconds*25 {
			all++
		}
		if len(line) < most {
			line = append(line, rate/50)
		} else if i >= seconds*25 {
			lost++
		}
	}
	return lost / float64(all)
}

func TestPace(t *testing.T) {
	p := newPace()
	if l := simulate(p, 200000, 60); l > 0 || p.rate != best {
		t.Error("a fast link:", l, p.rate)
	}
	if l := simulate(p, 60000, 600); l > .001 || p.rate < 28000 || p.rate > 80000 {
		t.Error("a slow link:", l, p.rate)
	}
	if l := simulate(p, 200000, 3600); l > 0 || p.rate != best {
		t.Error("fast again:", l, p.rate)
	}
	if simulate(p, 10000, 60); p.rate != worst {
		t.Error("hardly a link:", p.rate)
	}
}

// narrow is a link that carries so many bytes in a second.
type narrow struct {
	io.ReadWriter
	rate int
	next time.Time
}

func (n *narrow) Write(b []byte) (int, error) {
	if now := time.Now(); n.next.Before(now) {
		n.next = now
	}
	n.next = n.next.Add(time.Duration(len(b)) * time.Second / time.Duration(n.rate))
	time.Sleep(time.Until(n.next))
	return n.ReadWriter.Write(b)
}

type both struct {
	io.Reader
	io.Writer
}

// The real thing, with a link that has room for half of the best quality. All is
// ten times as fast as usual.
func TestNarrowLink(t *testing.T) {
	r, w := io.Pipe()
	ar, aw := io.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	const packets = 3500
	go func() {
		Send(ctx, &narrow{ReadWriter: both{ar, w}, rate: 10 * best / 2 / 8}, func(ctx context.Context, take func([]float32)) error {
			tick := time.NewTicker(2 * time.Millisecond)
			defer tick.Stop()
			for i := range packets {
				take(tone(i*frame, frame))
				select {
				case <-tick.C:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return io.EOF
		})
		w.Close()
		ar.Close()
	}()
	got, early, late, b := 0, 0, 0, make([]byte, largest)
	for {
		if _, err := io.ReadFull(r, b[:2]); err != nil {
			break
		}
		n := int(binary.BigEndian.Uint16(b))
		if n == ended || n == paused {
			break
		}
		if _, err := io.ReadFull(r, b[:n]); err != nil {
			break
		}
		if got++; got <= 50 {
			early += n
		} else {
			late = (late*49 + n*50) / 50
		}
		if got%ackEvery == 0 {
			aw.Write([]byte{1})
		}
	}
	if got < packets*85/100 {
		t.Error("only", got, "of", packets)
	}
	if late > early*7/10 {
		t.Error("bytes in a second at the end:", late, "at first:", early)
	}
}
