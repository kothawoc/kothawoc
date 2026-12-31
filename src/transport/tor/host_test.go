package tor

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"os"
	"testing"
	"time"
)

// Set TOR_TEST=1 to connect to an ordinary server through the real network.
func TestDialHost(t *testing.T) {
	if os.Getenv("TOR_TEST") == "" {
		t.Skip("needs the network")
	}
	_, k, _ := ed25519.GenerateKey(nil)
	tr, err := Open(t.TempDir(), k)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	if err := tr.Bootstrap(ctx, nil); err != nil {
		t.Fatal(err)
	}
	c, err := tr.DialHost(ctx, "example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	s := tls.Client(c, &tls.Config{ServerName: "example.com"})
	defer s.Close()
	if err := s.HandshakeContext(ctx); err != nil {
		t.Fatal(err)
	}
}
