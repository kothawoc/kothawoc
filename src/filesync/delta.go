package filesync

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync/atomic"

	"personalsync/delta"
	"personalsync/identity"
	"personalsync/link"
	"personalsync/store"
)

// deltaService is like contentService, for a file whose earlier version the asking
// device has. That one sends the signature of it, and gets a delta. See package delta.
const deltaService = "delta@personalsync.v1"

// fromSize is the size of files for which this is worth it.
const fromSize = 512 << 10

func (s *Service) sendDelta(_ *link.Link, ch link.Channel, extra []byte) {
	f, in := s.open(ch, extra)
	if f == nil {
		return
	}
	defer f.Close()
	if _, err := ch.Write([]byte{contentFollows}); err != nil {
		return
	}
	sig, err := delta.Receive(ch)
	if err != nil {
		return
	}
	if err := delta.Diff(in, sig, ch); err != nil {
		s.Log.Debug("changes not sent", "err", err)
	}
}

// fetchDelta fetches what has changed in a file. It returns nil if all of it has to be
// fetched.
func (s *Service) fetchDelta(ctx context.Context, peer identity.ID, r store.Record, from int64) io.ReadCloser {
	if r.Size-from < fromSize {
		return nil
	}
	s.mu.Lock()
	no := s.whole[r.Hash] || s.noDelta[peer]
	s.mu.Unlock()
	if no {
		return nil
	}
	old, size := s.Store.Present(r.Path)
	if old == nil {
		return nil
	}
	d := &patched{s: s, r: r, old: old}
	if size < fromSize {
		d.Close()
		return nil
	}
	var err error
	if d.sig, err = delta.Sign(old, size); err != nil || ctx.Err() != nil {
		d.Close()
		return nil
	}
	extra, err := json.Marshal(wanted{r.Path, r.Hash, from})
	if err != nil {
		d.Close()
		return nil
	}
	ch, err := s.Node.Open(peer, deltaService, extra)
	if err != nil {
		if errors.Is(err, link.ErrRefused) { // an older version of this program
			s.mu.Lock()
			s.noDelta[peer] = true
			s.mu.Unlock()
		}
		d.Close()
		return nil
	}
	d.ch, d.stop = ch, context.AfterFunc(ctx, func() { ch.Close() })
	var status [1]byte
	if _, err := io.ReadFull(ch, status[:]); err != nil || status[0] != contentFollows || d.sig.Send(ch) != nil {
		d.Close()
		return nil
	}
	d.Patched = delta.Patch(old, d.sig, counted{ch, &d.got})
	return d
}

type patched struct {
	*delta.Patched
	s    *Service
	r    store.Record
	old  io.Closer
	sig  *delta.Signature
	ch   link.Channel
	stop func() bool
	got  atomic.Int64
}

func (p *patched) Read(b []byte) (int, error) {
	n, err := p.Patched.Read(b)
	if err == io.EOF {
		// If the store wants it again, the result was wrong, as when the old version was
		// changed meanwhile.
		p.s.mu.Lock()
		if len(p.s.whole) > 1000 {
			clear(p.s.whole)
		}
		p.s.whole[p.r.Hash] = true
		p.s.mu.Unlock()
		p.s.Log.Info("fetched only what has changed", "path", p.r.Path, "bytes", p.got.Load(), "of", p.r.Size)
		p.s.fetched.Add(p.got.Load())
	}
	return n, err
}

func (p *patched) Close() error {
	if p.ch != nil {
		p.stop()
		p.ch.Close()
	}
	return p.old.Close()
}

type counted struct {
	io.Reader
	n *atomic.Int64
}

func (c counted) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	c.n.Add(int64(n))
	return n, err
}
