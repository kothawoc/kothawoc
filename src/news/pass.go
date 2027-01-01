package news

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/person"
	"personalsync/post"
)

// A device asks another for the groups it carries. The other one offers what it
// has, some at a time, sends those that are wanted, and goes on with new posts as
// they arrive.

const atOnce = 100 // posts offered

type request struct {
	Epoch  string            `json:"epoch,omitempty"`
	Groups map[string]uint64 `json:"groups"`
}

type offers struct {
	Epoch  string   `json:"epoch,omitempty"` // first, and alone
	Group  string   `json:"group,omitempty"`
	Offers []Offer  `json:"offers,omitempty"`
	Upto   uint64   `json:"upto,omitempty"`
	Gone   []string `json:"gone,omitempty"` // statements about removed devices
}

type wants struct {
	Keys []string `json:"keys"`
}

type content struct {
	Post []byte `json:"post"`           // empty if it was deleted meanwhile
	More bool   `json:"more,omitempty"` // the rest follows
}

const (
	mostGroups = 5000
	mostGone   = 500
	// mostMessage is for a piece of a post, or a list of some.
	mostMessage = 4 << 20
	onePiece    = 1 << 20
)

// Passer passes posts on between devices.
type Passer struct {
	Self  identity.ID
	Store *Store
	Log   *slog.Logger
	// May says who a device belongs to, and whether it is still trusted. It is
	// asked before each thing that is sent or taken.
	May func(identity.ID) (Peer, bool)
}

// Serve answers a device that wants posts, until the connection ends.
func (p *Passer) Serve(peer identity.ID, ch io.ReadWriteCloser) error {
	defer ch.Close()
	in, out := link.NewMessages(ch, mostMessage), json.NewEncoder(ch)
	var r request
	if err := in.Decode(&r); err != nil {
		return err
	}
	if len(r.Groups) > mostGroups {
		return errors.New("too many groups")
	}
	s := p.Store
	s.mu.Lock()
	epoch, seq := s.epoch, s.seq
	s.mu.Unlock()
	for g, since := range r.Groups {
		// A place further than this device ever got can come from before its data was
		// put back from a copy.
		if r.Epoch != epoch || since > seq {
			r.Groups[g] = 0
		}
	}
	if err := out.Encode(offers{Epoch: epoch}); err != nil {
		return err
	}
	answers, stop := make(chan wants), make(chan struct{})
	defer close(stop)
	go func() {
		defer close(answers)
		for {
			var w wants
			if in.Decode(&w) != nil {
				return
			}
			select {
			case answers <- w:
			case <-stop:
				return
			}
		}
	}()
	told := map[string]bool{}
	for {
		changed := s.Changed() // before looking, so that nothing is missed
		more := false
		for g, since := range r.Groups {
			to, ok := p.May(peer)
			if !ok {
				return errors.New("no longer trusted")
			}
			list, last := s.after(g, since, atOnce, to)
			if last == since && len(list) == 0 {
				continue
			}
			more = true
			o := offers{Group: g, Offers: list, Upto: last}
			for _, st := range s.goneIn(g) {
				if t := st.String(); !told[t] && len(o.Gone) < mostGone {
					told[t] = true
					o.Gone = append(o.Gone, t)
				}
			}
			if err := out.Encode(o); err != nil {
				return err
			}
			w, ok := <-answers
			if !ok {
				return io.EOF
			}
			offered := map[string]bool{}
			for _, x := range list {
				offered[x.Key] = true
			}
			for _, k := range w.Keys {
				if !offered[k] {
					return errors.New("asked for something that was not offered")
				}
				delete(offered, k)
				b, err := s.Outgoing(k, p.Self)
				if err != nil {
					b = nil
				}
				for more := true; more; {
					n := min(len(b), onePiece)
					more = n < len(b)
					if err := out.Encode(content{b[:n], more}); err != nil {
						return err
					}
					b = b[n:]
				}
			}
			r.Groups[g] = last
		}
		if more {
			continue
		}
		select {
		case <-changed:
		case <-answers:
			return io.EOF // it has nothing to say now
		}
	}
}

// Pull takes posts from a device until the connection ends, ctx does, or this
// device wants other groups. After a nil error, call it again at once.
func (p *Passer) Pull(ctx context.Context, peer identity.ID, ch io.ReadWriteCloser) error {
	s := p.Store
	who, ok := p.May(peer)
	if !ok {
		ch.Close()
		return errors.New("no longer trusted")
	}
	c, wanted, again := s.cursor(who)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-again:
			cancel()
		case <-ctx.Done():
		}
	}()
	defer ch.Close()
	defer context.AfterFunc(ctx, func() { ch.Close() })()
	err := p.pull(peer, ch, c.Epoch, wanted, again)
	select {
	case <-again:
		return nil
	default:
		return err
	}
}

func (p *Passer) pull(peer identity.ID, ch io.ReadWriter, epoch string, wanted map[string]uint64, again <-chan struct{}) error {
	s := p.Store
	in, out := link.NewMessages(ch, mostMessage), json.NewEncoder(ch)
	if err := out.Encode(request{epoch, wanted}); err != nil {
		return err
	}
	var hello offers
	if err := in.Decode(&hello); err != nil {
		return err
	}
	if hello.Epoch == "" {
		return errors.New("bad reply")
	}
	for {
		var o offers
		if err := in.Decode(&o); err != nil {
			return err
		}
		from, ok := p.May(peer)
		if !ok {
			return errors.New("no longer trusted")
		}
		if _, asked := wanted[o.Group]; !asked || len(o.Offers) > atOnce+10 || len(o.Gone) > mostGone {
			return errors.New("bad offer")
		}
		for _, t := range o.Gone {
			if st, err := person.ParseStatement(t); err == nil {
				s.Removed(st)
			}
		}
		w := wants{s.lacks(o.Offers)}
		if err := out.Encode(w); err != nil {
			return err
		}
		for range w.Keys {
			var b []byte
			for more := true; more; {
				var x content
				if err := in.Decode(&x); err != nil {
					return err
				}
				if len(b)+len(x.Post) > post.Most+mostHops*100 {
					return errors.New("the post is too large")
				}
				b, more = append(b, x.Post...), x.More && len(x.Post) > 0
			}
			if len(b) == 0 {
				continue
			}
			if _, err := s.Accept(b, from); err != nil {
				p.Log.Debug("post not taken", "group", o.Group, "err", err)
			}
		}
		if err := s.reached(peer, hello.Epoch, o.Group, o.Upto, again); err != nil {
			return err
		}
	}
}
