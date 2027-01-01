// Package tunnel carries TCP connections and UDP datagrams between trusted devices, so that a
// program on one can use a server that only the other can reach.
//
// Nothing can be reached unless the device it is reached through allows it.
package tunnel

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"personalsync/identity"
	"personalsync/link"
)

// Name is the service. The request has the address. The answer is a line: "ok",
// or why not. Then each side sends pieces with their length in front. An empty
// piece is the end. Without it the connection was cut off, and the program on
// this side must not take that for the end.
const Name = "tunnel@personalsync.v1"

const (
	dialTimeout = 10 * time.Second
	openTimeout = time.Minute // Tor can be slow
	maxPiece    = 32 << 10
	maxOpen     = 200 // connections of one device, more than a browser makes
	maxLine     = 500
	recheck     = time.Second
)

// Target checks an address like "8080", "localhost:8080" or "printer.lan:80", with
// "udp:" in front for datagrams,
// and always writes the same one in the same way.
func Target(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if rest, ok := strings.CutPrefix(s, UDP); ok {
		if strings.HasPrefix(rest, UDP) {
			return "", fmt.Errorf("%q is not an address such as 8080 or printer.lan:80", s)
		}
		t, err := Target(rest)
		if err != nil {
			return "", err
		}
		return UDP + t, nil
	}
	if !strings.Contains(s, ":") {
		s = "127.0.0.1:" + s
	}
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return "", fmt.Errorf("%q is not an address such as 8080 or printer.lan:80", s)
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", fmt.Errorf("%q is not a port from 1 to 65535", port)
	}
	if host == "" || host == "localhost" {
		host = "127.0.0.1"
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	} else if strings.ContainsFunc(host, func(r rune) bool {
		return !(r == '.' || r == '-' || r == '_' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z')
	}) || len(host) > 253 {
		return "", fmt.Errorf("%q is not a host name", host)
	}
	return net.JoinHostPort(host, strconv.FormatUint(n, 10)), nil
}

// Handler lets other devices reach what allowed says. Connections that are open
// are closed soon after it stops saying so.
func Handler(ctx context.Context, allowed func(peer identity.ID, target string) bool, log *slog.Logger) link.Handler {
	var mu sync.Mutex
	open := map[identity.ID]int{}
	return func(l *link.Link, ch link.Channel, extra []byte) {
		refuse := func(why string) { fmt.Fprintf(ch, "%.*s\n", maxLine-1, strings.ReplaceAll(why, "\n", " ")) }
		target, err := Target(string(extra))
		if err != nil || len(extra) > maxLine {
			refuse("not an address")
			return
		}
		if !allowed(l.Peer, target) {
			log.Info("tunnel refused", "peer", l.Peer.Fingerprint(), "to", target)
			refuse(target + " is not allowed there")
			return
		}
		mu.Lock()
		full := open[l.Peer] >= maxOpen
		if !full {
			open[l.Peer]++
		}
		mu.Unlock()
		if full {
			refuse("too many connections are open")
			return
		}
		defer func() {
			mu.Lock()
			defer mu.Unlock()
			if open[l.Peer]--; open[l.Peer] == 0 {
				delete(open, l.Peer)
			}
		}()
		d := net.Dialer{Timeout: dialTimeout}
		kind, addr := network(target)
		conn, err := d.DialContext(ctx, kind, addr)
		if err != nil {
			refuse(err.Error())
			return
		}
		log.Info("tunnel opened", "peer", l.Peer.Fingerprint(), "to", target)
		if _, err := io.WriteString(ch, "ok\n"); err != nil {
			conn.Close()
			return
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			tick := time.NewTicker(recheck)
			defer tick.Stop()
			for allowed(l.Peer, target) {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
			cancel()
		}()
		if c, ok := conn.(*net.TCPConn); ok {
			join(ctx, c, ch, ch)
		} else {
			serveUDP(ctx, conn, ch)
		}
	}
}

// ErrRefused is an answer of the other device.
var ErrRefused = errors.New("refused")

// Forward serves connections to ln by way of peer until ctx ends. report is
// called after each attempt, with nil if it worked.
func Forward(ctx context.Context, ln net.Listener, node *link.Node, peer identity.ID, target string, report func(error)) error {
	defer context.AfterFunc(ctx, func() { ln.Close() })()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		wg.Go(func() {
			conn := c.(*net.TCPConn)
			ch, r, err := open(node, peer, target)
			report(err)
			if err != nil {
				abort(conn)
				return
			}
			join(ctx, conn, ch, r)
			ch.Close()
		})
	}
}

func open(node *link.Node, peer identity.ID, target string) (link.Channel, io.Reader, error) {
	ch, err := node.Open(peer, Name, []byte(target))
	if err != nil {
		return nil, nil, err
	}
	late := time.AfterFunc(openTimeout, func() { ch.Close() })
	r := bufio.NewReaderSize(ch, maxPiece+2)
	line, err := r.ReadSlice('\n')
	if !late.Stop() && err == nil {
		err = errors.New("no answer in time")
	}
	if err != nil {
		ch.Close()
		return nil, nil, fmt.Errorf("the other device did not answer: %w", err)
	}
	if s := strings.TrimSpace(string(line)); s != "ok" {
		ch.Close()
		return nil, nil, fmt.Errorf("%w by the other device: %.*q", ErrRefused, maxLine, s)
	}
	return ch, r, nil
}

// abort makes the program at the other end see an error, not a normal end.
func abort(c *net.TCPConn) {
	c.SetLinger(0)
	c.Close()
}

// join copies both ways until both have ended, or one breaks.
func join(ctx context.Context, conn *net.TCPConn, ch link.Channel, r io.Reader) {
	defer context.AfterFunc(ctx, func() { ch.Close(); abort(conn) })()
	out := make(chan error, 1)
	go func() {
		err := send(ch, conn)
		if err != nil {
			ch.Close()
		}
		out <- err
	}()
	err := receive(conn, r)
	if err != nil {
		abort(conn) // also ends send
		ch.Close()
	}
	if errors.Join(err, <-out) != nil {
		abort(conn)
		return
	}
	conn.Close()
}

func send(ch io.Writer, conn io.Reader) error {
	b := make([]byte, 2+maxPiece)
	for {
		n, err := conn.Read(b[2:])
		if n > 0 {
			binary.BigEndian.PutUint16(b, uint16(n))
			if _, err := ch.Write(b[:2+n]); err != nil {
				return err
			}
		}
		if err == io.EOF {
			_, err = ch.Write([]byte{0, 0})
			return err
		}
		if err != nil {
			return err
		}
	}
}

func receive(conn *net.TCPConn, r io.Reader) error {
	var head [2]byte
	b := make([]byte, maxPiece)
	for {
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return errors.Join(errors.New("cut off"), err)
		}
		n := int(binary.BigEndian.Uint16(head[:]))
		if n == 0 {
			return conn.CloseWrite()
		}
		if n > maxPiece {
			return errors.New("piece is too large")
		}
		if _, err := io.ReadFull(r, b[:n]); err != nil {
			return errors.Join(errors.New("cut off"), err)
		}
		if _, err := conn.Write(b[:n]); err != nil {
			return err
		}
	}
}
