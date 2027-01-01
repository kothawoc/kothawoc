package app

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"personalsync/identity"
	"personalsync/transport/tcp"
)

// flaky does not reach anybody until it is up.
type flaky struct {
	*tcp.Transport
	up    atomic.Bool
	tries chan time.Time
}

func (*flaky) Name() string { return "flaky" }

func (f *flaky) Dial(ctx context.Context, id identity.ID) (net.Conn, error) {
	f.tries <- time.Now()
	if !f.up.Load() {
		return nil, errors.New("not now")
	}
	return f.Transport.Dial(ctx, id)
}

// After the device has slept it tries at once, and not when it would have.
func TestWake(t *testing.T) {
	a, b := linked(t)
	f := &flaky{Transport: &tcp.Transport{}, tries: make(chan time.Time, 99)}
	f.SetAddr(b.Profile.ID, b.listening.String())
	ended := make(chan bool)
	go func() { a.keepOne(a.ctx, f, a.log, b.Profile.ID); close(ended) }()
	<-f.tries
	select {
	case <-f.tries: // after at least 2 s; the next takes twice as long
	case <-time.After(10 * time.Second):
		t.Fatal("gave up")
	}
	time.Sleep(200 * time.Millisecond)
	f.up.Store(true)
	woken := time.Now()
	a.wake()
	if at := <-f.tries; at.Sub(woken) > time.Second {
		t.Error("tried after", at.Sub(woken))
	}
	until(t, "linked", func() bool { return a.node.Linked(b.Profile.ID, "flaky") })
	// Lost again, without waiting for a clock.
	a.node.Link(b.Profile.ID, "flaky").Close()
	select {
	case <-f.tries:
	case <-time.After(5 * time.Second):
		t.Fatal("not noticed")
	}
	ok(t, a.Profile.Untrust(b.Profile.ID))
	for _, l := range a.node.Links() {
		l.Close()
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("goes on with a removed device")
	}
}
