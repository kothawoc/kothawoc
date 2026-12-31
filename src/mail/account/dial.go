package account

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"time"
)

// Dialer connects to a server through Tor. addr can have a name, which must
// not be looked up in any other way.
type Dialer func(ctx context.Context, addr string) (net.Conn, error)

// ErrNoTor means that an account needs Tor, which cannot be used now.
var ErrNoTor = errors.New("this account is only used through Tor, which is not connected")

// Dial connects to one of the account's servers, with TLS if security says that it
// comes first. The settings for TLS are also returned, for later.
func (a Account) Dial(ctx context.Context, server, security string, conf *tls.Config, tor Dialer) (net.Conn, *tls.Config, error) {
	host, _, err := net.SplitHostPort(server)
	if err != nil {
		return nil, nil, err
	}
	if conf == nil {
		conf = &tls.Config{}
	}
	conf = conf.Clone()
	conf.ServerName = host
	limit := 30 * time.Second
	if a.Tor {
		limit = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var conn net.Conn
	switch {
	case !a.Tor:
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", server)
	case tor == nil:
		err = ErrNoTor
	default:
		conn, err = tor(ctx, server)
	}
	if err != nil {
		return nil, nil, err
	}
	if security == "tls" {
		t := tls.Client(conn, conf)
		if err := t.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, nil, err
		}
		conn = t
	}
	return conn, conf, nil
}
