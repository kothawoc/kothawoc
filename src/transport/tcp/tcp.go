// Package tcp is a direct TCP transport with addresses supplied by the caller.
package tcp

import (
	"context"
	"errors"
	"net"
	"sync"

	"personalsync/identity"
)

type Transport struct {
	// ListenAddr is "host:port". Port 0 picks a free one.
	ListenAddr string

	mu    sync.Mutex
	addrs map[identity.ID]string
}

// SetAddr records where a device can be reached.
func (t *Transport) SetAddr(peer identity.ID, addr string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.addrs == nil {
		t.addrs = map[identity.ID]string{}
	}
	t.addrs[peer] = addr
}

func (t *Transport) Name() string { return "tcp" }

func (t *Transport) Dial(ctx context.Context, peer identity.ID) (net.Conn, error) {
	t.mu.Lock()
	addr := t.addrs[peer]
	t.mu.Unlock()
	if addr == "" {
		return nil, errors.New("no address known for this device")
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

func (t *Transport) Listen(ctx context.Context) (net.Listener, error) {
	var lc net.ListenConfig
	return lc.Listen(ctx, "tcp", t.ListenAddr)
}
