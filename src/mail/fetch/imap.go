package fetch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-sasl"

	"personalsync/mail"
	"personalsync/mail/account"
)

const (
	// idleFor is how long to wait for news before looking in every folder.
	idleFor = 10 * time.Minute

	headerBatch = 200
)

func (f *Fetcher) connect(ctx context.Context, a account.Account, news func()) (*imapclient.Client, error) {
	conn, conf, err := f.dial(ctx, a)
	if err != nil {
		return nil, err
	}
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	o := &imapclient.Options{TLSConfig: conf, UnilateralDataHandler: &imapclient.UnilateralDataHandler{
		Mailbox: func(d *imapclient.UnilateralDataMailbox) {
			if d.NumMessages != nil {
				news()
			}
		},
	}}
	var c *imapclient.Client
	if a.Security == "starttls" {
		if c, err = imapclient.NewStartTLS(conn, o); err != nil {
			conn.Close()
			return nil, err
		}
	} else {
		c = imapclient.New(conn, o)
		if err := c.WaitGreeting(); err != nil {
			c.Close()
			return nil, err
		}
	}
	if caps := c.Caps(); caps.Has(imap.CapLoginDisabled) || !caps.Has(imap.CapIMAP4rev1) && caps.Has(imap.AuthCap(sasl.Plain)) {
		err = c.Authenticate(sasl.NewPlainClient("", a.User, a.Password))
	} else {
		err = c.Login(a.User, a.Password).Wait()
	}
	if err != nil {
		c.Close()
		var no *imap.Error
		if errors.As(err, &no) && no.Type == imap.StatusResponseTypeNo && no.Code != imap.ResponseCodeUnavailable {
			err = fmt.Errorf("%w: %w", errLogin, err)
		}
		return nil, err
	}
	return c, nil
}

func (f *Fetcher) imap(ctx context.Context, a account.Account, p *progress, log *slog.Logger) error {
	news := make(chan struct{}, 1)
	c, err := f.connect(ctx, a, func() {
		select {
		case news <- struct{}{}:
		default:
		}
	})
	if err != nil {
		return err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	var pl *places
	if a.Back != 0 {
		if pl, err = f.loadPlaces(a); err != nil {
			return err
		}
	}

	for {
		var failed error
		// The first folder last, as that is the one to wait in.
		for _, folder := range slices.Backward(a.Folders) {
			select {
			case <-news:
			default:
			}
			if err := f.folder(c, a, folder, p, pl, log); err != nil {
				var no *imap.Error
				if !errors.As(err, &no) {
					return err // the connection is of no more use
				}
				failed = errors.Join(failed, fmt.Errorf("folder %s: %w", folder.Remote, err))
			}
		}
		worked, err := f.back(c, a, pl, log)
		if err != nil {
			var no *imap.Error
			if !errors.As(err, &no) {
				return err
			}
			failed = errors.Join(failed, fmt.Errorf("sending changes back: %w", err))
		}
		if failed != nil {
			return failed
		}
		if worked {
			continue // new mail is only told about while the first folder is selected
		}
		if !c.Caps().Has(imap.CapIdle) && !c.Caps().Has(imap.CapIMAP4rev2) {
			c.Logout().Wait() // some servers do not answer
			return nil        // keep comes back later
		}
		idle, err := c.Idle()
		if err != nil {
			return err
		}
		timer := time.NewTimer(min(idleFor, max(f.every(), time.Second)))
	waiting:
		for {
			var here <-chan struct{}
			if pl != nil {
				here = f.Files.Changed()
				if len(f.differ(pl)) > 0 {
					break waiting // it was changed since back looked
				}
			}
			select {
			case <-ctx.Done():
				break waiting
			case <-c.Closed():
				timer.Stop()
				return errors.New("the server closed the connection")
			case <-news:
				break waiting
			case <-timer.C:
				break waiting
			case <-here:
				wait(ctx, f.calm()) // more often follows
			}
		}
		timer.Stop()
		if err := errors.Join(idle.Close(), idle.Wait()); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// folder fetches what is new in one folder.
func (f *Fetcher) folder(c *imapclient.Client, a account.Account, folder account.Folder, p *progress, pl *places, log *slog.Logger) error {
	sel, err := c.Select(folder.Remote, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return err
	}
	pos := p.Folders[folder.Remote]
	if pos.Validity != sel.UIDValidity || pos.Next == 0 {
		pos = position{Validity: sel.UIDValidity, Next: 1}
	}
	if sel.NumMessages == 0 {
		return nil
	}
	found, err := c.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{{{Start: imap.UID(pos.Next), Stop: 0}}}, Since: since(a)}, nil).Wait()
	if err != nil {
		return err
	}
	// "N:*" always includes the last message, even if that is before N.
	uids := slices.DeleteFunc(found.AllUIDs(), func(u imap.UID) bool { return uint32(u) < pos.Next })
	slices.Sort(uids)
	added, held := 0, false
	defer func() {
		if err := f.savePlaces(a, pl); err != nil {
			log.Warn("cannot remember where mail is", "err", err)
		}
		if added > 0 {
			log.Info("fetched mail", "folder", folder.Local, "messages", added)
		}
	}()
	for part := range slices.Chunk(uids, headerBatch) {
		n, some, err := f.batch(c, a, folder, part, sel.UIDValidity, pl, log)
		added += n
		if err != nil {
			return err
		}
		if held = held || some; held {
			continue // from there again next time. What is here is recognised
		}
		pos.Next = uint32(part[len(part)-1]) + 1
		p.Folders[folder.Remote] = pos
		if err := f.save(a, p); err != nil {
			return err
		}
	}
	return nil
}

// batch fetches the messages that are not known yet. It looks at the headers
// first, as another device may already have fetched them. held says that the server
// did not give some that it has.
func (f *Fetcher) batch(c *imapclient.Client, a account.Account, folder account.Folder, uids []imap.UID, validity uint32, pl *places, log *slog.Logger) (added int, held bool, err error) {
	header := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, Peek: true}
	list, err := c.Fetch(imap.UIDSetNum(uids...), &imap.FetchOptions{
		UID: true, Flags: true, InternalDate: true, RFC822Size: true, BodySection: []*imap.FetchItemBodySection{header},
	}).Collect()
	if err != nil {
		return 0, false, err
	}
	type item struct {
		key    string
		header []byte
		*imapclient.FetchMessageBuffer
	}
	var want []item
	for _, m := range list {
		if !slices.Contains(uids, m.UID) {
			continue // news about another message
		}
		h := m.FindBodySection(header)
		if len(strings.TrimSpace(string(h))) == 0 {
			h = fmt.Appendf(nil, "no header %d %d", m.InternalDate.Unix(), m.RFC822Size)
		}
		key := key(a, folder.Remote, h)
		if f.Files.Known(key) {
			if err := mail.Mark(f.Files, key, names(m.Flags)); err != nil {
				return added, false, err
			}
			f.note(pl, key, folder.Remote, validity, m.UID, h)
			continue
		}
		if m.RFC822Size > largest {
			log.Warn("message too large, left on the server", "folder", folder.Remote, "bytes", m.RFC822Size)
			continue
		}
		want = append(want, item{key, h, m})
	}
	if len(want) == 0 {
		return 0, false, nil
	}
	byUID := map[imap.UID]item{}
	var set imap.UIDSet
	for _, m := range want {
		byUID[m.UID] = m
		set.AddNum(m.UID)
	}
	whole := &imap.FetchItemBodySection{Peek: true}
	get := func(set imap.UIDSet) error {
		bodies := c.Fetch(set, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{whole}})
		// Each is kept as soon as it is here, so that a link that breaks often gets on
		// too, and only one is in memory.
		for next := bodies.Next(); next != nil; next = bodies.Next() {
			b, err := next.Collect()
			if err != nil {
				return errors.Join(err, bodies.Close())
			}
			m, ok := byUID[b.UID]
			content := b.FindBodySection(whole)
			if !ok || content == nil {
				continue
			}
			delete(byUID, b.UID)
			twice, tags := f.look(content, folder.Local)
			if twice {
				continue
			}
			ok, err = mail.Deliver(f.Files, m.key, content, mail.State{Folder: folder.Local, Flags: names(m.Flags), Tags: tags, Received: m.InternalDate})
			if err != nil {
				bodies.Close()
				return err
			}
			if ok {
				added++
			}
			f.note(pl, m.key, folder.Remote, validity, m.UID, m.header)
		}
		return bodies.Close()
	}
	var no *imap.Error
	if err := get(set); err != nil && !errors.As(err, &no) {
		return added, false, err
	}
	if len(byUID) == 0 {
		return added, false, nil
	}
	// Deleted meanwhile, or the server failed. Look again to find out.
	left, err := c.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{set}}, nil).Wait()
	if err != nil {
		return added, false, err
	}
	failed := 0
	for _, u := range left.AllUIDs() {
		if _, ok := byUID[u]; !ok {
			continue
		}
		// Alone, so that one that cannot be read does not keep the others away.
		err := get(imap.UIDSetNum(u))
		if err != nil && !errors.As(err, &no) {
			return added, held, err
		}
		if _, ok := byUID[u]; !ok {
			continue
		}
		if err == nil {
			err = fmt.Errorf("the server did not send message %d", u)
		}
		if failed++; failed > 10 { // it is not about single ones
			return added, held, err
		}
		held = true
		log.Warn("one message cannot be fetched now", "folder", folder.Remote, "id", u, "err", err)
	}
	return added, held, nil
}

func (f *Fetcher) checkIMAP(ctx context.Context, a account.Account) (out []string, err error) {
	c, err := f.connect(ctx, a, func() {})
	if err != nil {
		return nil, err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	list, err := c.List("", "*", nil).Collect()
	if err != nil {
		return nil, err
	}
	for _, l := range list {
		if slices.Contains(l.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(l.Attrs, imap.MailboxAttrNonExistent) {
			continue
		}
		s, err := c.Status(l.Mailbox, &imap.StatusOptions{NumMessages: true}).Wait()
		if err != nil || s.NumMessages == nil {
			out = append(out, l.Mailbox)
			continue
		}
		out = append(out, fmt.Sprintf("%s (%d messages)", l.Mailbox, *s.NumMessages))
	}
	c.Logout().Wait() // some servers do not answer
	return out, nil
}

func names(flags []imap.Flag) (l []string) {
	for _, f := range flags {
		l = append(l, string(f))
	}
	return l
}
