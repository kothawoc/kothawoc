// Package sound carries the sound of one device to another, as it plays.
//
// The sender writes packets, each after its length in two bytes. The receiver
// answers with a byte for every few packets, so that the sender knows when the
// link is too slow. It then lowers the quality, and if that is not enough leaves
// some out instead of falling behind.
package sound

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/opus"
)

const (
	Rate     = 48000 // samples in a second
	Channels = 2

	frame    = Rate / 50 // samples in a packet
	ackEvery = 10
	most     = 150 // packets on their way: 3 seconds
	largest  = 4000

	ended  = 0      // instead of a length: this was all
	paused = 0xffff // it is silent now; nothing is sent until that ends
	silent = 50     // packets until then
)

// Recorder gives the sound of this device to take, until the context ends or
// something fails. The samples of the channels take turns.
type Recorder func(ctx context.Context, take func([]float32)) error

// Player plays what fill puts in, until the context ends or something fails.
type Player func(ctx context.Context, fill func([]float32)) error

// ErrEnded says that the sender does not want to go on.
var ErrEnded = errors.New("the sound has ended")

// Send sends what is recorded until the context ends, or the other side does not
// want any more.
func Send(ctx context.Context, c io.ReadWriter, record Recorder) error {
	e, err := opus.NewEncoder(opus.WithSampleRate(Rate), opus.WithChannels(Channels), opus.WithApplication(opus.ApplicationAudio), opus.WithBitrate(best))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var sent, got atomic.Int64
	go func() {
		b := make([]byte, 64)
		for {
			n, err := c.Read(b)
			got.Add(int64(n * ackEvery))
			if err != nil {
				cancel(err)
				return
			}
		}
	}()
	packets := make(chan []byte, 25)
	written := make(chan struct{})
	go func() {
		defer close(written)
		for p := range packets {
			if _, err := c.Write(p); err != nil {
				cancel(err)
				return
			}
		}
	}()

	var in []float32
	quiet, pace := 0, newPace()
	buf := make([]byte, largest)
	one := func(s []float32) {
		waiting := sent.Load() - got.Load()
		if rate, changed := pace.next(waiting >= many || len(packets) > cap(packets)/2); changed {
			e.SetBitrate(rate)
		}
		if waiting >= most {
			return
		}
		p := []byte{0xff, 0xff}
		if isSilent(s) {
			quiet++
		} else {
			quiet = 0
		}
		if quiet > silent {
			return
		}
		if quiet < silent {
			n, err := e.EncodeFloat32(s, buf)
			if err != nil {
				cancel(err)
				return
			}
			p = append(binary.BigEndian.AppendUint16(nil, uint16(n)), buf[:n]...)
		}
		select {
		case packets <- p:
			if quiet < silent {
				sent.Add(1)
			}
		default:
			if quiet == silent {
				quiet-- // it has to be said
			}
		}
	}
	err = record(ctx, func(s []float32) {
		in = append(in, s...)
		for len(in) >= frame*Channels {
			one(in[:frame*Channels])
			in = in[:copy(in, in[frame*Channels:])]
		}
	})
	if ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	close(packets)
	// Nothing else may write meanwhile. The caller closes c if this hangs.
	select {
	case <-written:
		c.Write([]byte{0, ended})
	case <-time.After(time.Second):
	}
	return err
}

func isSilent(s []float32) bool {
	for _, x := range s {
		if x > 1e-5 || x < -1e-5 {
			return false
		}
	}
	return true
}

// Receive plays what comes, after the given delay, which evens out the link. It
// returns ErrEnded if the sender said so. The caller has to close c when the
// context ends.
func Receive(ctx context.Context, c io.ReadWriter, play Player, delay time.Duration) error {
	d, err := opus.NewDecoderWithOutput(Rate, Channels)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	b := newBuffer(delay)
	go func() {
		p, out := make([]byte, largest), make([]float32, 6*frame*Channels)
		for i := 1; ; i++ {
			if _, err := io.ReadFull(c, p[:2]); err != nil {
				cancel(err)
				return
			}
			n := binary.BigEndian.Uint16(p)
			switch {
			case n == ended:
				cancel(ErrEnded)
				return
			case n == paused:
				b.pause()
				i--
				continue
			case n > largest:
				cancel(errors.New("not understood"))
				return
			}
			if _, err := io.ReadFull(c, p[:n]); err != nil {
				cancel(err)
				return
			}
			k, err := d.DecodeToFloat32(p[:n], out)
			if err != nil {
				cancel(err)
				return
			}
			b.put(out[:k*Channels])
			if i%ackEvery == 0 {
				if _, err := c.Write([]byte{1}); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	err = play(ctx, b.fill)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

// buffer evens out the arrival. It is all in samples of both channels.
type buffer struct {
	mu      sync.Mutex
	q       []float32
	delay   int
	waiting bool // for enough to begin
	quiet   bool // nothing is missing, it is just silent
}

const longest = 2 * Rate * Channels

func newBuffer(delay time.Duration) *buffer {
	return &buffer{delay: samples(delay), waiting: true}
}

func samples(d time.Duration) int { return int(d*Rate/time.Second) * Channels }

func (b *buffer) put(s []float32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.quiet = false
	b.q = append(b.q, s...)
	if len(b.q) > 2*b.delay+samples(200*time.Millisecond) { // a rush after a gap
		b.q = b.q[:copy(b.q, b.q[len(b.q)-b.delay:])]
	}
}

func (b *buffer) pause() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.quiet = true
	b.waiting = false // what little there is may go
}

func (b *buffer) fill(out []float32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.waiting && len(b.q) < b.delay {
		clear(out)
		return
	}
	b.waiting = false
	n := copy(out, b.q)
	b.q = b.q[:copy(b.q, b.q[n:])]
	if n < len(out) {
		clear(out[n:])
		b.waiting = true
		if !b.quiet { // the link needs more time
			b.delay = min(longest, b.delay*3/2)
		}
	}
}
