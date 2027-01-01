package fetch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/knadh/go-pop3"

	"personalsync/mail"
	"personalsync/mail/account"
)

// connected hands over a connection that is already there.
type connected struct{ net.Conn }

func (c connected) Dial(string, string) (net.Conn, error) { return c.Conn, nil }

// busy gives up on a server that stops answering.
type busy struct{ net.Conn }

func (c busy) Read(b []byte) (int, error) {
	c.Conn.SetReadDeadline(time.Now().Add(quiet))
	return c.Conn.Read(b)
}

var errUIDL = errors.New("the server cannot tell messages apart (UIDL)")

// lost tells a broken connection from an answer that says no.
func lost(err error) bool {
	var n net.Error
	return errors.As(err, &n) || errors.Is(err, io.EOF) || strings.Contains(err.Error(), "unknown response")
}

// later reports whether the login may work soon (RFC 2449 and 3206).
func later(err error) bool {
	s := strings.ToUpper(err.Error())
	return strings.Contains(s, "[IN-USE]") || strings.Contains(s, "[LOGIN-DELAY]") || strings.Contains(s, "[SYS/TEMP]")
}

func (f *Fetcher) connectPOP3(ctx context.Context, a account.Account) (*pop3.Conn, net.Conn, error) {
	conn, _, err := f.dial(ctx, a)
	if err != nil {
		return nil, nil, err
	}
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	c, err := pop3.New(pop3.Opt{Dialer: connected{busy{conn}}}).NewConn()
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	if err := c.Auth(a.User, a.Password); err != nil {
		conn.Close()
		if !lost(err) && !later(err) {
			err = fmt.Errorf("%w: %w", errLogin, err)
		}
		return nil, nil, err
	}
	return c, conn, nil
}

func (f *Fetcher) pop3(ctx context.Context, a account.Account, p *progress, log *slog.Logger) error {
	c, conn, err := f.connectPOP3(ctx, a)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	ids, err := c.Uidl(0)
	if err != nil {
		return fmt.Errorf("%w: %w", errUIDL, err)
	}
	sizes := map[int]int{}
	if list, err := c.List(0); err == nil {
		for _, m := range list {
			sizes[m.ID] = m.Size
		}
	}
	had, seen := p.Seen, map[string]bool{} // without those that have gone from the server
	for _, m := range ids {
		if had[m.UID] {
			seen[m.UID] = true
		}
	}
	p.Seen = seen
	added := 0
	defer func() {
		if added > 0 {
			log.Info("fetched mail", "folder", "Inbox", "messages", added)
		}
	}()
	todo := 0
	for _, m := range ids {
		if had[m.UID] { // not seen, as some servers give two messages the same
			continue
		}
		if sizes[m.ID] > largest {
			log.Warn("message too large, left on the server", "bytes", sizes[m.ID])
		} else if ok, err := f.popMessage(c, a, m.ID); errors.Is(err, errNotGiven) {
			log.Warn("one message cannot be fetched now", "id", m.UID, "err", err)
			continue
		} else if err != nil {
			return errors.Join(err, f.save(a, p))
		} else if ok {
			added++
		}
		seen[m.UID] = true
		if todo++; todo%50 == 0 {
			if err := f.save(a, p); err != nil {
				return err
			}
		}
	}
	if todo > 0 {
		if err := f.save(a, p); err != nil {
			return err
		}
	}
	c.Quit() // some servers do not answer, and nothing was marked for deletion
	return nil
}

var errNotGiven = errors.New("the server did not give it")

func (f *Fetcher) popMessage(c *pop3.Conn, a account.Account, id int) (bool, error) {
	get := func(cmd string, args ...any) ([]byte, error) {
		b, err := c.Cmd(cmd, true, args...)
		if err != nil {
			return nil, err
		}
		return bytes.TrimPrefix(b.Bytes(), []byte("\xef\xbb\xbf")), nil // some servers add this
	}
	old := func(b []byte) bool {
		at := received(b)
		return a.Days > 0 && at.Unix() != 0 && at.Before(since(a))
	}
	if h, err := get("TOP", id, 0); err == nil && (f.Files.Known(key(a, "INBOX", h)) || old(h)) {
		return false, nil
	}
	b, err := get("RETR", id)
	if err != nil && !lost(err) {
		return false, fmt.Errorf("%w: %w", errNotGiven, err)
	}
	if err != nil {
		return false, err
	}
	if old(b) { // the server may not know TOP
		return false, nil
	}
	k := key(a, "INBOX", b)
	if f.Files.Known(k) {
		return false, nil
	}
	twice, tags := f.look(b, "Inbox")
	if twice {
		return false, nil
	}
	return mail.Deliver(f.Files, k, b, mail.State{Folder: "Inbox", Tags: tags, Received: received(b)})
}

// received works out when a message arrived. POP3 does not say, and it must be
// the same on every device.
func received(b []byte) time.Time {
	if m, err := netmail.ReadMessage(bytes.NewReader(b)); err == nil {
		if r := m.Header.Get("Received"); r != "" {
			if t, err := netmail.ParseDate(strings.TrimSpace(r[strings.LastIndex(r, ";")+1:])); err == nil {
				return t
			}
		}
		if t, err := m.Header.Date(); err == nil {
			return t
		}
	}
	return time.Unix(0, 0)
}

func (f *Fetcher) checkPOP3(ctx context.Context, a account.Account) ([]string, error) {
	c, conn, err := f.connectPOP3(ctx, a)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	n, _, err := c.Stat()
	if err != nil {
		return nil, err
	}
	if _, err := c.Uidl(0); err != nil {
		return nil, fmt.Errorf("%w: %w", errUIDL, err)
	}
	c.Quit()
	return []string{fmt.Sprintf("INBOX (%d messages)", n)}, nil
}
