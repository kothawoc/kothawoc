package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/mail"
	"personalsync/mail/moxserver"
	"personalsync/profile"
	"personalsync/store"
)

// connectTimeout covers one whole attempt. Tor often needs 30 seconds or more
// just to build the circuits, so giving up early would only start that again.
const connectTimeout = 5 * time.Minute

// The ping service sends back what it receives. It shows that either side can
// open a channel.
const pingService = "ping@personalsync.v1"

// serveMail runs the local mail server. Its folder is only a copy of the synced
// mail, and is filled again if it is deleted.
func serveMail(ctx context.Context, ln net.Listener, p *profile.Profile, files *store.Store, pass string, log *slog.Logger) error {
	st := p.Storage()
	key, err := st.MailKey()
	if err != nil {
		ln.Close()
		return err
	}
	server, err := moxserver.Open(moxserver.Options{
		Dir: filepath.Join(p.State, st.Mail), Password: pass, Bodies: mail.OpenBodies(files), Disk: st.MailDisk, Key: key,
	})
	if err != nil {
		ln.Close()
		return err
	}
	defer server.Close()
	fp := sha256.Sum256(p.ID[:])
	sync := &mail.Syncer{Files: files, Server: server, Device: hex.EncodeToString(fp[:4]), Log: log}
	// Programs can connect once everything is there.
	for {
		if err = files.Scan(ctx); err == nil {
			err = sync.Sync()
		}
		if err == nil {
			break
		}
		if ctx.Err() == nil {
			log.Error("mail not ready, will try again", "err", err)
		}
		if !sleep(ctx, 10*time.Second) {
			ln.Close()
			return nil
		}
	}
	server.Serve(ln)
	log.Info("mail ready", "addr", ln.Addr())
	sync.Run(ctx)
	return nil
}

func serveDAV(ctx context.Context, ln net.Listener, h http.Handler, log *slog.Logger) {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(end)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		log.Error("calendars and contacts stopped", "err", err)
		return
	}
	<-done
}

// keepOne links to a device for as long as it is trusted.
func (a *App) keepOne(ctx context.Context, t link.Transport, log *slog.Logger, peer identity.ID) {
	const first, most = 2 * time.Second, 2 * time.Minute
	wait := first
	for ctx.Err() == nil {
		if !a.node.Trusted(peer) {
			return
		}
		if l := a.node.Link(peer, t.Name()); l != nil {
			wait = first
			select {
			case <-l.Done():
				sleep(ctx, first)
			case <-ctx.Done():
			}
			continue
		}
		woken := a.wakes()
		dctx, cancel := context.WithTimeout(ctx, connectTimeout)
		_, err := a.node.Connect(dctx, t, peer)
		cancel()
		if err == nil || errors.Is(err, link.ErrDuplicate) {
			continue
		}
		if ctx.Err() == nil {
			log.Info("not reachable yet, will keep trying", "retry", wait, "err", err)
		}
		// The random part stops two devices retrying in step.
		select {
		case <-time.After(wait + rand.N(wait/2)):
			wait = min(wait*2, most)
		case <-woken:
			wait = first
		case <-ctx.Done():
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func servePing(_ *link.Link, ch link.Channel, _ []byte) {
	io.Copy(ch, io.LimitReader(ch, 1024))
}

func ping(l *link.Link, log *slog.Logger) {
	log = log.With("peer", l.Peer.Fingerprint(), "via", l.Via)
	start := time.Now()
	ch, err := l.Open(pingService, nil)
	if err != nil {
		select {
		case <-l.Done(): // ended, often because it was a duplicate
		case <-time.After(time.Second):
			log.Warn("ping failed", "err", err)
		}
		return
	}
	defer ch.Close()
	const msg = "ping"
	ch.Write([]byte(msg))
	ch.CloseWrite()
	if b, err := io.ReadAll(io.LimitReader(ch, 1024)); err != nil || string(b) != msg {
		log.Warn("ping failed", "got", string(b), "err", err)
		return
	}
	log.Info("ping answered", "took", time.Since(start).Round(time.Millisecond))
}

// listenLocal only accepts addresses that other devices cannot reach, because
// the password is sent unencrypted.
func listenLocal(addr string) (net.Listener, error) {
	a, err := net.ResolveTCPAddr("tcp", addr)
	if err != nil {
		return nil, err
	}
	if !a.IP.IsLoopback() {
		return nil, fmt.Errorf("%s can be reached by other devices, use 127.0.0.1", addr)
	}
	return net.ListenTCP("tcp", a)
}
