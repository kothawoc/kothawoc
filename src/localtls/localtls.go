// Package localtls offers TLS to programs on this device that insist on it.
package localtls

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// CAFile is the certificate for programs to trust.
	CAFile  = "tls_ca.pem"
	keyFile = "tls_key.pem"
	years   = 10
	renew   = 30 * 24 * time.Hour
)

// Secrets stores files that may have to be encrypted, such as a profile.
type Secrets interface {
	ReadSecret(name string) ([]byte, error)
	WriteSecret(name string, b []byte) error
}

// Load returns the certificate for this device, making one the first time and
// when it is about to end.
//
// It is signed by an authority made for it, as many programs do not accept a
// certificate that vouches for itself. The authority is only valid for this
// device's own addresses, and its key is never saved. So trusting it does not
// let anyone make other certificates.
func Load(dir string, secret Secrets) (tls.Certificate, error) {
	ca := filepath.Join(dir, CAFile)
	_, caErr := os.Stat(ca)
	var c tls.Certificate
	b, err := secret.ReadSecret(keyFile)
	if err == nil {
		c, err = tls.X509KeyPair(b, b)
	}
	if err == nil && caErr == nil && time.Until(c.Leaf.NotAfter) > renew {
		return c, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return c, fmt.Errorf("%s: %w. Delete it to get a new one", filepath.Join(dir, keyFile), err)
	}
	caPEM, keyPEM, err := create(time.Now())
	if err != nil {
		return c, err
	}
	// The key last: once it is there, both are.
	if err := errors.Join(put(ca, caPEM), secret.WriteSecret(keyFile, keyPEM)); err != nil {
		return c, err
	}
	return tls.X509KeyPair(keyPEM, keyPEM)
}

func create(now time.Time) (ca, leaf []byte, err error) {
	caKey, err1 := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	key, err2 := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sn1, err3 := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	sn2, err4 := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return nil, nil, err
	}
	from, to := now.Add(-time.Hour), now.AddDate(years, 0, 0)
	v4, v6 := net.IPv4(127, 0, 0, 1).To4(), net.IPv6loopback
	root := &x509.Certificate{
		SerialNumber: sn1, NotBefore: from, NotAfter: to,
		Subject:               pkix.Name{CommonName: "personalsync, only for this device, " + now.Format("2006-01-02")},
		BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{"localhost"},
		PermittedIPRanges: []*net.IPNet{{IP: v4, Mask: net.CIDRMask(32, 32)}, {IP: v6, Mask: net.CIDRMask(128, 128)}},
	}
	caDER, err := x509.CreateCertificate(rand.Reader, root, root, caKey.Public(), caKey)
	if err != nil {
		return nil, nil, err
	}
	if root, err = x509.ParseCertificate(caDER); err != nil {
		return nil, nil, err
	}
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: sn2, NotBefore: from, NotAfter: to, Subject: pkix.Name{CommonName: "localhost"},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{v4, v6},
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, root, key.Public(), caKey)
	if err != nil {
		return nil, nil, err
	}
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	ca = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	leaf = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k})
	leaf = append(leaf, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	return ca, append(leaf, ca...), nil
}

func put(name string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), filepath.Base(name)+"-*") // only the user can read it
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}

// Forward accepts TLS connections and passes their content on to a service at
// to, until ctx ends.
func Forward(ctx context.Context, ln net.Listener, cert tls.Certificate, to string) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	defer context.AfterFunc(ctx, func() { ln.Close() })()
	conf := &tls.Config{Certificates: []tls.Certificate{cert}}
	for {
		c, err := ln.Accept()
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return err
		}
		if err != nil { // such as too many open files
			time.Sleep(100 * time.Millisecond)
			continue
		}
		wg.Go(func() { forward(ctx, tls.Server(c, conf), to) })
	}
}

func forward(ctx context.Context, c *tls.Conn, to string) {
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.NetConn().Close() })()
	hctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if c.HandshakeContext(hctx) != nil {
		return
	}
	s, err := net.Dial("tcp", to)
	if err != nil {
		return
	}
	defer s.Close()
	go func() {
		_, err := io.Copy(s, c)
		if err != nil {
			s.Close()
			return
		}
		s.(*net.TCPConn).CloseWrite() // there may still be an answer
	}()
	io.Copy(c, s)
}
