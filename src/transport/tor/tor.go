// Package tor is a transport over Tor onion services. A device's address comes
// from its key, so nothing but the key is needed to reach it.
package tor

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net"
	"os"

	arti "github.com/bounce-chat/go-arti"

	"personalsync/identity"
)

// port is the virtual port on the onion address. It is not opened locally.
const port = 22

type Transport struct {
	client *arti.Client
	key    ed25519.PrivateKey
}

// Status reports progress while connecting to the Tor network.
type Status = arti.Status

// Open starts Tor with its state in dir. It does not wait for the network.
func Open(dir string, key ed25519.PrivateKey) (*Transport, error) {
	// go-arti says it creates this, but fails if it is missing.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c, err := arti.Open(arti.Config{DataDir: dir})
	if err != nil {
		return nil, fmt.Errorf("start tor: %w", err)
	}
	return &Transport{client: c, key: key}, nil
}

// Bootstrap connects to the Tor network, which can take minutes the first
// time. progress may be nil, and is not called any more when this returns.
func (t *Transport) Bootstrap(ctx context.Context, progress func(Status)) error {
	if progress != nil {
		updates := t.client.StatusUpdates()
		stop := pass(updates, progress)
		defer func() { t.client.Unsubscribe(updates); stop() }()
	}
	return t.client.Bootstrap(ctx)
}

// pass calls f with what comes. After stop has returned it does so no more: a late
// "100 %" would hide that Tor is ready.
func pass(from <-chan Status, f func(Status)) (stop func()) {
	end, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			select {
			case s, ok := <-from:
				if !ok {
					return
				}
				f(s)
			case <-end:
				return
			}
		}
	}()
	return func() { close(end); <-ended }
}

func (t *Transport) Name() string { return "tor" }

func (t *Transport) Dial(ctx context.Context, peer identity.ID) (net.Conn, error) {
	return t.client.DialContext(ctx, "tcp", fmt.Sprintf("%s:%d", peer.Onion(), port))
}

// DialHost connects to an ordinary server through Tor. The name is looked up
// there too.
func (t *Transport) DialHost(ctx context.Context, addr string) (net.Conn, error) {
	return t.client.DialContext(ctx, "tcp", addr)
}

// Listen starts this device's onion service. It returns at once, but it can be
// some minutes before other devices can reach it.
func (t *Transport) Listen(ctx context.Context) (net.Listener, error) {
	svc, err := t.client.Listen(ctx, arti.OnionConfig{
		PrivateKey: identity.TorKey(t.key),
		Ports:      []int{port},
		NoWait:     true,
	})
	if err != nil {
		return nil, err
	}
	// The two addresses must match or nobody could find us.
	var self identity.ID
	copy(self[:], t.key.Public().(ed25519.PublicKey))
	if got := svc.ID() + ".onion"; got != self.Onion() {
		svc.Close()
		return nil, fmt.Errorf("onion address %s does not match device key (%s)", got, self.Onion())
	}
	return svc, nil
}

func (t *Transport) Close() error { return t.client.Close() }
