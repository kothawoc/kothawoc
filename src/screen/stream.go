package screen

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sync"
	"time"
)

// The stream works on any connection that keeps what is sent in order: a link over
// Tor or the local network, or a direct path. Each piece has a header:
//
//	length (4 bytes), number (4 bytes), flags (1 byte)
//
// The other side says for each that it was shown, with its number and one byte that
// is 1 if it needs a whole picture. From how long that takes, the sender learns what
// the connection can carry, and sends no more than that, so that little waits on the
// way.

// Encoder and Decoder are what vp8 has.
type Encoder interface {
	Encode(p Picture, key, still bool) (data []byte, isKey bool, err error)
	Rate(kbps int)
	Sharp() bool
	Close()
}

type Decoder interface {
	Decode([]byte) (Picture, error)
	Close()
}

const (
	header    = 9
	mostPiece = 1 << 24
	flagKey   = 1
	flagTest  = 2 // no picture, only to see how long the answer takes

	leastRate = 80 // 1000 bits per second
	firstRate = 600
	mostRate  = 12000
	tick      = time.Second / 25
	waitsMost = 150 * time.Millisecond // that pieces may queue on the way
	silence   = time.Minute            // without any answer
)

var errEnded = errors.New("the desktop ended it")

type sent struct {
	n     uint32
	at    time.Time
	bytes int
}

// pace finds out how much can be sent.
type pace struct {
	rate    float64       // 1000 bits per second
	best    time.Duration // for an answer when nothing else is on the way
	before  time.Time     // the last answer
	lowered time.Time
	flying  []sent
	// Lately, so much came through in so much time in which something was on the way.
	bytes, secs float64
	real        float64 // from that, 1000 bits per second
}

// answered takes the answer to n, and says whether it was one that was awaited.
func (p *pace) answered(n uint32, now time.Time) bool {
	i := 0
	for i < len(p.flying) && p.flying[i].n != n {
		i++
	}
	if i == len(p.flying) {
		return false
	}
	x := p.flying[i]
	p.flying = p.flying[i+1:]
	took := now.Sub(x.at)
	if p.best == 0 { // the first is a tiny one
		p.best, p.before = took, now
		return true
	}
	p.best = min(p.best+time.Millisecond, took) // it may get longer as time goes by
	// The way is only taken by one piece at a time.
	from := x.at.Add(p.best)
	if p.before.After(from) {
		from = p.before
	}
	p.before = now
	d := max(now.Sub(from).Seconds(), 0.0001)
	keep := math.Exp(-d)
	p.bytes, p.secs = p.bytes*keep+float64(x.bytes), p.secs*keep+d
	p.real = p.bytes * 8 / 1000 / p.secs
	own := time.Duration(float64(x.bytes*8) / 1000 / p.real * float64(time.Second))
	switch waits := took - p.best - own; {
	case waits > waitsMost || own > 2*waitsMost:
		if now.Sub(p.lowered) > max(p.best, 100*time.Millisecond) { // once for each queue
			p.rate = max(leastRate, min(p.rate*0.95, p.real*0.85))
			p.lowered = now
		}
	case float64(x.bytes*8) > p.rate*1000*tick.Seconds()/2: // it was made use of
		p.rate = min(mostRate, p.rate*1.04)
	}
	return true
}

// free says whether another piece may be sent now.
func (p *pace) free(now time.Time) bool {
	if len(p.flying) == 0 || p.best == 0 {
		return len(p.flying) == 0
	}
	bytes := 0
	for _, x := range p.flying {
		bytes += x.bytes
	}
	// Pictures may be larger than wanted. The way is kept busy all the same.
	room := max(p.rate, 0.85*p.real) * 1000 / 8 * (p.best + waitsMost).Seconds()
	return float64(bytes) < room && now.Sub(p.flying[0].at) < p.best+4*waitsMost
}

// Send shows the screen at the other end of c, until ctx is done, or either side
// ends it. It closes c.
func Send(ctx context.Context, c io.ReadWriteCloser, s Source, e Encoder) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	go func() {
		select {
		case <-s.Done():
			cancel(errEnded)
		case <-ctx.Done():
		}
	}()
	var (
		mu    sync.Mutex
		p     = pace{rate: firstRate, flying: []sent{{0, time.Now(), 1}}}
		key   = true
		heard = time.Now()
	)
	go func() {
		var b [5]byte
		for {
			if _, err := io.ReadFull(c, b[:]); err != nil {
				cancel(io.EOF)
				return
			}
			mu.Lock()
			heard = time.Now()
			good := p.answered(binary.BigEndian.Uint32(b[:]), heard)
			key = key || b[4] == 1
			mu.Unlock()
			if !good {
				cancel(errors.New("answer to nothing"))
				return
			}
		}
	}()
	if _, err := c.Write([]byte{0, 0, 0, 1, 0, 0, 0, 0, flagTest, 0}); err != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return err
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	fresh := false // there is something that was not sent yet
	for n := uint32(0); ; {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-t.C:
		}
		now := time.Now()
		mu.Lock()
		ready, whole, rate := p.free(now), key, p.rate
		quiet := len(p.flying) > 0 && now.Sub(p.flying[0].at) > silence && now.Sub(heard) > silence
		mu.Unlock()
		if quiet {
			return errors.New("the other device does not answer")
		}
		if !ready {
			continue // what changes meanwhile is seen with the next one
		}
		pic, changed, err := s.Grab()
		if err != nil {
			return err
		}
		if pic.W == 0 {
			continue
		}
		fresh = fresh || changed
		// The first picture after a change is coarse. When it is quiet, it gets better.
		if !fresh && !whole && e.Sharp() {
			continue
		}
		e.Rate(int(rate))
		data, isKey, err := e.Encode(pic, whole, !fresh)
		if err != nil {
			return err
		}
		if len(data) == 0 {
			continue
		}
		fresh = false
		n++
		b := make([]byte, header, header+len(data))
		binary.BigEndian.PutUint32(b, uint32(len(data)))
		binary.BigEndian.PutUint32(b[4:], n)
		if isKey {
			b[8] = flagKey
		}
		mu.Lock()
		p.flying = append(p.flying, sent{n, time.Now(), len(data)})
		if isKey {
			key = false
		}
		mu.Unlock()
		if _, err := c.Write(append(b, data...)); err != nil {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return err
		}
	}
}

// Receive calls show with the pictures that come over c, until ctx is done or either
// side ends it. It closes c.
func Receive(ctx context.Context, c io.ReadWriteCloser, d Decoder, show func(Picture)) error {
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	lost := true // until there is a whole picture
	for {
		var h [header]byte
		if _, err := io.ReadFull(c, h[:]); err != nil {
			return over(ctx, err)
		}
		n := binary.BigEndian.Uint32(h[:])
		if n == 0 || n > mostPiece {
			return errors.New("bad piece")
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(c, data); err != nil {
			return over(ctx, err)
		}
		test := h[8]&flagTest != 0
		answer := [5]byte(h[4:9])
		answer[4] = 0
		if !test && (!lost || h[8]&flagKey != 0) {
			p, err := d.Decode(data)
			lost = err != nil
			if err == nil && p.W != 0 {
				show(p)
			}
		}
		if lost {
			answer[4] = 1
		}
		if _, err := c.Write(answer[:]); err != nil {
			return over(ctx, err)
		}
	}
}

func over(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return io.EOF
	}
	return err
}
