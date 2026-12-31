package sound

import (
	"context"
	"encoding/binary"
	"io"
	"sync"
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

// narrow is a link that carries so many bytes for each packet that is recorded.
// Real time would make the test depend on how busy the computer is.
type narrow struct {
	io.ReadWriter
	mu   sync.Mutex
	more *sync.Cond
	room int
}

func (n *narrow) carry(bytes int) {
	n.mu.Lock()
	n.room = min(n.room, 0) + bytes // what was not used is lost
	n.mu.Unlock()
	n.more.Signal()
}

func (n *narrow) Write(b []byte) (int, error) {
	n.mu.Lock()
	for n.room <= 0 {
		n.more.Wait()
	}
	n.room -= len(b)
	n.mu.Unlock()
	return n.ReadWriter.Write(b)
}

type both struct {
	io.Reader
	io.Writer
}

// The real thing, with a link that has room for half of the best quality. All is
// up to ten times as fast as usual.
func TestNarrowLink(t *testing.T) {
	t.Parallel()
	r, w := io.Pipe()
	ar, aw := io.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	const packets = 3500
	link := &narrow{ReadWriter: both{ar, w}}
	link.more = sync.NewCond(&link.mu)
	go func() {
		Send(ctx, link, func(ctx context.Context, take func([]float32)) error {
			tick := time.NewTicker(2 * time.Millisecond)
			defer tick.Stop()
			for i := range packets {
				take(tone(i*frame, frame))
				link.carry(best / 2 / 8 / 50)
				select {
				case <-tick.C:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			for range 200 { // so that the rest gets there
				link.carry(largest)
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
