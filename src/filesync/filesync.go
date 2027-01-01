// Package filesync keeps a store the same on linked devices.
//
// Each device pulls from the others. It asks for the records it has not seen,
// fetches content it lacks, and leaves the request open to hear of changes as
// they happen. Changes also travel through devices in between, so two devices
// that are never online together still get each other's changes.
package filesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/store"
)

const (
	changesService = "changes@personalsync.v1"
	contentService = "content@personalsync.v1"

	fetches = 32 // at once per device, as each takes a round trip over Tor
)

type Service struct {
	Node  *link.Node
	Store *store.Store
	Log   *slog.Logger
	// Rescan is how often to check every file, in case a change was not
	// noticed. Default 1 minute.
	Rescan time.Duration
	// Retry is how long to wait after a problem, doubling up to 1 minute.
	// Default 1 second.
	Retry time.Duration

	mu      sync.Mutex
	pulls   map[identity.ID]chan struct{} // signalled when there is a new link
	whole   map[store.Hash]bool           // content that a delta was used for once
	noDelta map[identity.ID]bool          // devices that do not know deltaService
	fetched atomic.Int64                  // bytes of deltas, for tests
}

// Register adds the services other devices use. Call it before linking.
func (s *Service) Register() {
	if s.Log == nil {
		s.Log = slog.New(slog.DiscardHandler)
	}
	if s.Rescan <= 0 {
		s.Rescan = time.Minute
	}
	if s.Retry <= 0 {
		s.Retry = time.Second
	}
	s.Node.Services[changesService] = s.sendChanges
	s.Node.Services[contentService], s.Node.Services[deltaService] = s.sendContent, s.sendDelta
	s.whole, s.noDelta = map[store.Hash]bool{}, map[identity.ID]bool{}
}

// item is one message to a device that is pulling. The first gives the epoch,
// and each one after that has a record.
type item struct {
	Epoch  string        `json:"epoch,omitempty"`
	Seq    uint64        `json:"seq,omitempty"`
	Record *store.Record `json:"record,omitempty"`
	// Leaving means that the sender will not keep the file.
	Leaving bool `json:"leaving,omitempty"`
}

func (s *Service) sendChanges(_ *link.Link, ch link.Channel, extra []byte) {
	var c store.Cursor
	if json.Unmarshal(extra, &c) != nil {
		return
	}
	gone := make(chan struct{})
	go func() { io.Copy(io.Discard, ch); close(gone) }()
	out := json.NewEncoder(ch)
	first := true
	for {
		changed := s.Store.Changed() // before Since, so that nothing is missed
		epoch, list := s.Store.Since(c)
		if first && out.Encode(item{Epoch: epoch}) != nil {
			return
		}
		for _, x := range list {
			if out.Encode(item{Seq: x.Seq, Record: &x.Record, Leaving: x.Leaving}) != nil {
				return
			}
			c = store.Cursor{Epoch: epoch, Seq: x.Seq}
		}
		first = false
		select {
		case <-changed:
		case <-gone:
			return
		}
	}
}

// errAgain means that this device now wants something else.
var errAgain = errors.New("starting again")

type wanted struct {
	Path string     `json:"path"`
	Hash store.Hash `json:"hash"`
	From int64      `json:"from,omitempty"` // leave out this many bytes
}

// The first byte of an answer to a content request.
const (
	contentFollows = 'c'
	contentGone    = 'g'
	contentError   = 'e'
)

func (s *Service) sendContent(_ *link.Link, ch link.Channel, extra []byte) {
	f, in := s.open(ch, extra)
	if f == nil {
		return
	}
	defer f.Close()
	if _, err := ch.Write([]byte{contentFollows}); err == nil {
		io.Copy(ch, in)
	}
}

// open returns a file that was asked for, to be closed, and what to send of it. Or it
// answers that there is none.
func (s *Service) open(ch link.Channel, extra []byte) (io.Closer, io.Reader) {
	var w wanted
	if json.Unmarshal(extra, &w) != nil {
		return nil, nil
	}
	f, err := s.Store.OpenContent(w.Path, w.Hash)
	switch {
	case errors.Is(err, store.ErrGone):
		ch.Write([]byte{contentGone})
		return nil, nil
	case err != nil:
		s.Log.Warn("cannot send file", "path", w.Path, "err", err)
		ch.Write([]byte{contentError})
		return nil, nil
	}
	var in io.Reader = f
	if w.From != 0 {
		st, err := f.Stat()
		if err != nil || w.From < 0 || w.From > st.Size() {
			f.Close()
			ch.Write([]byte{contentError})
			return nil, nil
		}
		in = io.NewSectionReader(f, w.From, st.Size()-w.From)
	}
	return f, in
}

func (s *Service) fetch(peer identity.ID) store.Fetch {
	return func(ctx context.Context, r store.Record, from int64) (io.ReadCloser, error) {
		if d := s.fetchDelta(ctx, peer, r, from); d != nil {
			return d, nil
		}
		extra, err := json.Marshal(wanted{r.Path, r.Hash, from})
		if err != nil {
			return nil, err
		}
		ch, err := s.Node.Open(peer, contentService, extra)
		if err != nil {
			return nil, err
		}
		stop := context.AfterFunc(ctx, func() { ch.Close() })
		var status [1]byte
		_, err = io.ReadFull(ch, status[:])
		if err == nil && status[0] == contentFollows {
			return &content{ch, stop}, nil
		}
		stop()
		ch.Close()
		switch {
		case err != nil:
			return nil, fmt.Errorf("fetching %s: %w", r.Path, err)
		case status[0] == contentGone:
			return nil, store.ErrGone
		}
		return nil, fmt.Errorf("fetching %s: the other device could not read it", r.Path)
	}
}

type content struct {
	link.Channel
	stop func() bool
}

func (c *content) Close() error { c.stop(); return c.Channel.Close() }

// OnLink starts pulling from a newly linked device, or moves to the new link
// if it is better. Call it for every link.
func (s *Service) OnLink(ctx context.Context, l *link.Link) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pulls == nil {
		s.pulls = map[identity.ID]chan struct{}{}
	}
	if kick := s.pulls[l.Peer]; kick != nil {
		select {
		case kick <- struct{}{}:
		default:
		}
		return
	}
	kick := make(chan struct{}, 1)
	s.pulls[l.Peer] = kick
	go s.keepPulling(ctx, l.Peer, kick)
}

func (s *Service) keepPulling(ctx context.Context, peer identity.ID, kick chan struct{}) {
	log := s.Log.With("peer", peer.Fingerprint())
	wait := s.Retry
	for {
		s.mu.Lock()
		l := s.Node.Best(peer)
		if l == nil || ctx.Err() != nil {
			delete(s.pulls, peer) // the next link starts this again
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()

		pctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-kick:
					if s.Node.Best(peer) != l {
						cancel()
					}
				case <-pctx.Done():
					return
				}
			}
		}()
		err := s.pull(pctx, l, log, func() { wait = s.Retry })
		moved := pctx.Err() != nil
		cancel()
		<-done
		if moved {
			continue
		}
		if errors.Is(err, errAgain) {
			continue
		}
		if errors.Is(err, link.ErrRefused) {
			log.Info("other device does not sync files")
		} else {
			log.Debug("sync interrupted", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
	}
}

// progress works out how far through the sequence we have got when records
// finish out of order.
type progress struct {
	mu      sync.Mutex
	started []uint64
	done    map[uint64]bool
	upTo    uint64
	active  int
	failed  error
	changed int
	idle    chan struct{} // signalled when nothing is in progress
}

func (p *progress) start(seq uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.started = append(p.started, seq)
	p.active++
}

func (p *progress) finish(seq uint64, changed bool, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active--; p.active == 0 {
		select {
		case p.idle <- struct{}{}:
		default:
		}
	}
	if changed {
		p.changed++
	}
	if err != nil {
		p.failed = err // and stay behind this one, so it is sent again
		return
	}
	p.done[seq] = true
	for len(p.started) > 0 && p.done[p.started[0]] {
		p.upTo = p.started[0]
		delete(p.done, p.upTo)
		p.started = p.started[1:]
	}
}

// pull takes in changes over l until it fails or ctx ends.
func (s *Service) pull(ctx context.Context, l *link.Link, log *slog.Logger, ok func()) error {
	session := s.Store.Session(l.Peer)
	cursor := session.Cursor
	extra, err := json.Marshal(cursor)
	if err != nil {
		return err
	}
	ch, err := l.Open(changesService, extra)
	if err != nil {
		return err
	}
	defer ch.Close()
	defer context.AfterFunc(ctx, func() { ch.Close() })()
	in := link.NewMessages(ch, 4<<20)
	var hello item
	if err := in.Decode(&hello); err != nil {
		return err
	}
	if hello.Epoch == "" {
		return errors.New("bad reply")
	}
	if hello.Epoch != cursor.Epoch {
		cursor = store.Cursor{Epoch: hello.Epoch}
	}

	// Stop fetching when this returns, and wait for it.
	fctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer func() {
		cancel()
		ch.Close() // or reading from it would go on
	}()

	p := &progress{done: map[uint64]bool{}, upTo: cursor.Seq, idle: make(chan struct{}, 1)}
	save := func() error {
		p.mu.Lock()
		c := store.Cursor{Epoch: cursor.Epoch, Seq: p.upTo}
		p.mu.Unlock()
		return s.Store.SetCursor(l.Peer, c, session)
	}
	defer save()
	slots := make(chan struct{}, fetches)
	fetch := s.fetch(l.Peer)
	apply := func(x item) {
		holder := &session
		if x.Leaving {
			holder = nil
		}
		changed, err := s.Store.ApplyFrom(fctx, *x.Record, fetch, holder)
		if errors.Is(err, store.ErrGone) {
			err = nil // a newer record is on its way
		}
		if err != nil && fctx.Err() == nil {
			log.Warn("could not sync file", "path", x.Record.Path, "err", err)
		}
		p.finish(x.Seq, changed, err)
	}
	items, ended := make(chan item), make(chan error, 1)
	wg.Go(func() {
		for {
			var x item
			if err := in.Decode(&x); err != nil {
				ended <- err
				return
			}
			select {
			case items <- x:
			case <-fctx.Done():
				return
			}
		}
	})
	for n := 1; ; n++ {
		select {
		case err := <-ended:
			return err
		case <-session.Ended:
			return errAgain
		case x := <-items:
			if x.Record == nil {
				continue
			}
			p.start(x.Seq)
			if x.Record.Deleted {
				// Needs no fetching, and may make room for what follows.
				apply(x)
				break
			}
			select {
			case slots <- struct{}{}:
			case <-session.Ended:
				return errAgain // and stop fetching what may not be wanted now
			case <-fctx.Done():
				return fctx.Err()
			}
			wg.Go(func() { defer func() { <-slots }(); apply(x) })
			if n%256 == 0 {
				if err := save(); err != nil {
					return err
				}
			}
		case <-p.idle:
			p.mu.Lock()
			active, failed, changed := p.active, p.failed, p.changed
			if active == 0 {
				p.changed = 0
			}
			p.mu.Unlock()
			if active > 0 {
				continue // more has started since
			}
			if err := save(); err != nil {
				return err
			}
			if changed > 0 {
				log.Info("synced", "files", changed, "via", l.Via)
			}
			if failed != nil {
				return failed // start again from the first one that failed
			}
			ok()
		}
	}
}

// Run watches for local changes until ctx ends. It returns early only if the
// folder cannot be scanned at the start.
func (s *Service) Run(ctx context.Context) error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		s.Log.Warn("cannot watch for changes, will check regularly instead", "err", err)
		watcher = &fsnotify.Watcher{} // its nil channels never deliver
	} else {
		defer watcher.Close()
		warned := false
		s.Store.WatchDir = func(dir string) {
			if err := watcher.Add(dir); err != nil && !warned {
				warned = true
				s.Log.Warn("cannot watch every folder, will also check regularly", "err", err)
			}
		}
	}
	if err := s.Store.Scan(ctx); errors.Is(err, store.ErrFolderMissing) {
		return err
	} else if err != nil {
		s.Log.Warn("some files could not be read", "err", err)
	}
	const quiet = 200 * time.Millisecond // let a burst of changes finish
	timer := time.NewTimer(s.Rescan)
	defer timer.Stop()
	soon := false
	lastErr := ""
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-watcher.Events:
			if !soon {
				soon = true
				timer.Reset(quiet)
			}
		case err := <-watcher.Errors:
			s.Log.Debug("watching", "err", err)
			soon = true
			timer.Reset(quiet)
		case <-timer.C:
			soon = false
			next := s.Rescan
			msg := ""
			if err := s.Store.Scan(ctx); err != nil && ctx.Err() == nil {
				msg = err.Error()
				next = min(next, 5*time.Second)
			}
			if msg != lastErr && msg != "" {
				s.Log.Warn("scan incomplete, will try again", "err", msg)
			}
			lastErr = msg
			timer.Reset(next)
		}
	}
}
