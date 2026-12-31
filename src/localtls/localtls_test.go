package localtls

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestForward(t *testing.T) {
	dir := t.TempDir()
	cert, err := Load(dir, plain(dir))
	check(t, err)
	again, err := Load(dir, plain(dir))
	check(t, err)
	if !bytes.Equal(cert.Certificate[0], again.Certificate[0]) {
		t.Error("not the same certificate the second time")
	}
	if st, err := os.Stat(filepath.Join(dir, keyFile)); err != nil || st.Mode().Perm() != 0o600 {
		t.Error("others can read the key", err)
	}
	ca, err := os.ReadFile(filepath.Join(dir, CAFile))
	check(t, err)
	if bytes.Contains(ca, []byte("PRIVATE")) {
		t.Error("private key in the public file")
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)

	// The service answers only after the program has finished sending.
	service, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	defer service.Close()
	go func() {
		for {
			c, err := service.Accept()
			if err != nil {
				return
			}
			b, _ := io.ReadAll(c)
			c.Write(b)
			c.Close()
		}
	}()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- Forward(ctx, ln, cert, service.Addr().String()) }()
	big := make([]byte, 3<<20)
	rand.Read(big)
	for _, name := range []string{"localhost", "127.0.0.1", "::1"} {
		c, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: pool, ServerName: name})
		check(t, err)
		_, err = c.Write(big)
		check(t, err)
		check(t, c.CloseWrite())
		if got, err := io.ReadAll(c); err != nil || !bytes.Equal(got, big) {
			t.Error(name, len(got), err)
		}
		c.Close()
	}
	if _, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: pool, ServerName: "example.org"}); err == nil {
		t.Error("accepted for another name")
	}
	if _, err := tls.Dial("tcp", ln.Addr().String(), nil); err == nil {
		t.Error("accepted without trust")
	}
	idle, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: pool, ServerName: "localhost"})
	check(t, err)
	defer idle.Close()
	silent, err := net.Dial("tcp", ln.Addr().String())
	check(t, err)
	defer silent.Close()
	cancel()
	select {
	case err := <-done:
		check(t, err)
	case <-time.After(5 * time.Second):
		t.Error("does not stop")
	}
}

func TestRenewed(t *testing.T) {
	dir := t.TempDir()
	ca, key, err := create(time.Now().AddDate(-years, 0, 10))
	check(t, err)
	check(t, put(filepath.Join(dir, CAFile), ca))
	check(t, put(filepath.Join(dir, keyFile), key))
	c, err := Load(dir, plain(dir))
	check(t, err)
	if time.Until(c.Leaf.NotAfter) < renew {
		t.Error("not renewed")
	}
	check(t, os.WriteFile(filepath.Join(dir, keyFile), []byte("x"), 0o600))
	if _, err := Load(dir, plain(dir)); err == nil {
		t.Error("replaced a damaged file without asking")
	}
}

// plain stores secrets as they are.
type plain string

func (p plain) ReadSecret(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(string(p), name))
}
func (p plain) WriteSecret(name string, b []byte) error {
	return os.WriteFile(filepath.Join(string(p), name), b, 0o600)
}
