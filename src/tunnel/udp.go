package tunnel

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"personalsync/identity"
	"personalsync/link"
)

// UDP stands before an address for datagrams, such as "udp:127.0.0.1:53".
//
// Each program that sends some has a channel of its own, where a piece is a
// datagram. They are not lost or swapped on the way, but may come late. Those that
// a link is too slow for are dropped, as on any network.
const UDP = "udp:"

const (
	udpIdle    = 2 * time.Minute // without one either way, the channel is closed
	udpLargest = 65507
	udpWaiting = 64 // datagrams
)

// network splits a target for net.Dial.
func network(target string) (string, string) {
	if addr, ok := strings.CutPrefix(target, UDP); ok {
		return "udp", addr
	}
	return "tcp", target
}

// queue takes datagrams without waiting.
type queue chan []byte

func (q queue) put(b []byte) {
	if len(b) == 0 {
		return // that would be the end
	}
	select {
	case q <- append([]byte(nil), b...):
	default:
	}
}

// flow carries datagrams between a channel and a program until one ends, ctx does,
// or nothing came for a while. write gives one to the program.
func flow(ctx context.Context, ch link.Channel, r io.Reader, q queue, write func([]byte) error) {
	ctx, cancel := context.WithCancel(ctx)
	idle := time.AfterFunc(udpIdle, cancel)
	defer idle.Stop()
	defer context.AfterFunc(ctx, func() { ch.Close() })()
	go func() {
		defer cancel()
		b := make([]byte, 2+udpLargest)
		for {
			select {
			case <-ctx.Done():
				return
			case p := <-q:
				idle.Reset(udpIdle)
				binary.BigEndian.PutUint16(b, uint16(len(p)))
				if _, err := ch.Write(b[:2+copy(b[2:], p)]); err != nil {
					return
				}
			}
		}
	}()
	defer ch.Close()
	defer cancel()
	b := make([]byte, 2+udpLargest)
	for {
		if _, err := io.ReadFull(r, b[:2]); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(b))
		if n == 0 || n > udpLargest {
			return
		}
		if _, err := io.ReadFull(r, b[2:2+n]); err != nil {
			return
		}
		idle.Reset(udpIdle)
		if err := write(b[2 : 2+n]); errors.Is(err, net.ErrClosed) {
			return // other errors are about this one only
		}
	}
}

// serveUDP is the side of the server. It closes conn.
func serveUDP(ctx context.Context, conn net.Conn, ch link.Channel) {
	q := make(queue, udpWaiting)
	go func() {
		b := make([]byte, udpLargest)
		for {
			n, err := conn.Read(b)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil { // such as nobody listening there, which may change
				select {
				case <-ctx.Done():
					return
				case <-time.After(100 * time.Millisecond):
				}
				continue
			}
			q.put(b[:n])
		}
	}()
	defer conn.Close()
	flow(ctx, ch, ch, q, func(b []byte) error { _, err := conn.Write(b); return err })
}

// ForwardUDP is like Forward, for datagrams.
func ForwardUDP(ctx context.Context, conn *net.UDPConn, node *link.Node, peer identity.ID, target string, report func(error)) error {
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	var wg sync.WaitGroup
	defer wg.Wait()
	var mu sync.Mutex
	from := map[netip.AddrPort]queue{}
	b := make([]byte, udpLargest)
	for {
		n, who, err := conn.ReadFromUDPAddrPort(b)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return err
		}
		if err != nil {
			continue // about one that was sent before
		}
		mu.Lock()
		q := from[who]
		if q == nil && len(from) < maxOpen {
			q = make(queue, udpWaiting)
			from[who] = q
			wg.Go(func() {
				defer func() {
					mu.Lock()
					defer mu.Unlock()
					delete(from, who)
				}()
				ch, r, err := open(node, peer, target)
				report(err)
				if err != nil {
					// Programs try again and again. One answer a second is enough.
					select {
					case <-ctx.Done():
					case <-time.After(time.Second):
					}
					return
				}
				flow(ctx, ch, r, q, func(b []byte) error { _, err := conn.WriteToUDPAddrPort(b, who); return err })
			})
		}
		mu.Unlock()
		if q != nil {
			q.put(b[:n])
		}
	}
}
