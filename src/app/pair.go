package app

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/skip2/go-qrcode"

	"personalsync/identity"
	"personalsync/lan"
	"personalsync/link"
	"personalsync/pairing"
)

const (
	codeLasts  = 5 * time.Minute
	joinLasts  = 10 * time.Minute // Tor may still have to start
	proofLasts = 30 * time.Second
	askLasts   = 3 * time.Minute
	lanStays   = time.Minute // for the first link after pairing
	maxWrong   = 5
)

// PairState is what to show about pairing.
type PairState struct {
	// Phase is "" for nothing, "show" while the code is shown, "join" while
	// connecting to a device whose code was read, "ask" when the user has to
	// decide about joining two groups, "done" or "failed".
	Phase   string    `json:"phase"`
	Code    string    `json:"code,omitempty"`
	QR      string    `json:"qr,omitempty"` // an image, as a data: address
	Expires time.Time `json:"expires,omitzero"`
	Device  string    `json:"device,omitempty"` // the other one
	Others  int       `json:"others,omitempty"` // devices in its group
	Friend  bool      `json:"friend,omitempty"` // it is about another person, whose name Device has
	Text    string    `json:"text,omitempty"`   // progress, or what went wrong
}

type pairState struct {
	PairState
	id     int // rises with each attempt, so that an old one changes nothing
	cancel context.CancelFunc
	answer chan bool
}

// begin ends any attempt that is going on and starts a new one.
func (a *App) begin(lasts time.Duration, s PairState) (context.Context, int) {
	ctx, cancel := context.WithTimeout(a.ctx, lasts)
	a.mu.Lock()
	if a.pair.cancel != nil {
		a.pair.cancel()
	}
	a.node.SetGuest(nil)
	id := a.pair.id + 1
	a.pair = pairState{PairState: s, id: id, cancel: cancel}
	a.mu.Unlock()
	a.changed()
	return ctx, id
}

func (a *App) setPair(id int, change func(*pairState)) bool {
	a.mu.Lock()
	ok := a.pair.id == id
	if ok {
		change(&a.pair)
	}
	a.mu.Unlock()
	if ok {
		a.changed()
	}
	return ok
}

// CancelPairing ends pairing, or clears its result.
func (a *App) CancelPairing() { a.begin(0, PairState{}) }

// AnswerPairing answers whether to join two groups.
func (a *App) AnswerPairing(merge bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pair.Phase != "ask" {
		return errors.New("there is no question to answer")
	}
	select {
	case a.pair.answer <- merge:
	default:
	}
	return nil
}

func (a *App) side(id int, peer identity.ID, code pairing.Code) (*pairing.Side, error) {
	if code.Friend {
		return a.friendSide(id, peer, code.Secret)
	}
	peers, err := a.Profile.Peers()
	if err != nil {
		return nil, err
	}
	others := 0
	for _, p := range peers {
		if p.ID != peer {
			others++
		}
	}
	return &pairing.Side{
		Self: a.Profile.ID, Peer: peer, Secret: code.Secret,
		Me:    pairing.Info{Name: a.Profile.Name(), Others: others},
		Merge: a.askPair(id, false),
		Trust: func(them pairing.Info) error { return a.group.Add(peer, them.Name) },
	}, nil
}

// askPair asks the user whether to go on.
func (a *App) askPair(id int, friend bool) func(context.Context, pairing.Info) bool {
	return func(ctx context.Context, them pairing.Info) bool {
		answer := make(chan bool, 1)
		if !a.setPair(id, func(s *pairState) {
			s.PairState = PairState{Phase: "ask", Device: them.Name, Others: them.Others, Friend: friend}
			s.answer = answer
		}) {
			return false
		}
		ctx, cancel := context.WithTimeout(ctx, askLasts)
		defer cancel()
		ok := false
		select {
		case ok = <-answer:
		case <-ctx.Done():
		}
		a.setPair(id, func(s *pairState) {
			s.PairState = PairState{Phase: "join", Device: them.Name, Text: "Waiting for the answer on " + them.Name, Friend: friend}
		})
		return ok
	}
}

func (a *App) paired(id int, them pairing.Info, err error) {
	a.setPair(id, func(s *pairState) {
		if err == nil {
			s.PairState = PairState{Phase: "done", Device: them.Name, Friend: s.Friend}
		} else {
			a.log.Info("not paired", "err", err)
			s.PairState = PairState{Phase: "failed", Device: them.Name, Text: err.Error(), Friend: s.Friend}
		}
		s.cancel()
	})
}

// ShowCode starts pairing mode. For five minutes, or until it was used, a
// device that knows the code can pair. With friend it is for another person.
func (a *App) ShowCode(friend bool) error {
	if friend && !a.group.Certified() {
		return errNoCard
	}
	offer, stopLAN := []netip.AddrPort(nil), func() {}
	if a.on("lan") {
		offer, stopLAN = a.lan.Invite(a.ctx)
		// Few, as each makes the QR code harder to read. IPv4 first, as it is
		// what home networks always have.
		slices.SortStableFunc(offer, func(a, b netip.AddrPort) int { return cmp.Compare(a.Addr().BitLen(), b.Addr().BitLen()) })
		offer = offer[:min(len(offer), 4)]
	}
	code := pairing.New(a.Profile.ID, offer)
	code.Friend = friend
	png, err := qrcode.Encode(code.String(), qrcode.Medium, -6)
	if err != nil {
		stopLAN()
		return err
	}
	ctx, id := a.begin(codeLasts, PairState{
		Phase: "show", Friend: friend, Code: code.String(), Expires: time.Now().Add(codeLasts).Round(time.Second),
		QR: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
	})
	var mu sync.Mutex // one device at a time
	wrong, used := 0, false
	guest := func(peer identity.ID, ch link.Channel) {
		mu.Lock()
		defer mu.Unlock()
		if used || ctx.Err() != nil {
			return
		}
		side, err := a.side(id, peer, code)
		if err != nil {
			a.log.Error("cannot pair", "err", err)
			return
		}
		// Someone who does not know the code must not keep others out for long.
		gctx, cancel := context.WithTimeout(a.ctx, proofLasts+askLasts)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		early := time.AfterFunc(proofLasts, cancel)
		defer early.Stop()
		side.Met = func(pairing.Info) { early.Stop(); used = true }
		them, err := side.Show(gctx, ch)
		if errors.Is(err, pairing.ErrWrongCode) {
			if wrong++; wrong == maxWrong {
				used = true
			}
		}
		if used {
			a.paired(id, them, err)
		}
	}
	a.mu.Lock()
	if a.pair.id == id {
		a.node.SetGuest(guest)
	}
	a.mu.Unlock()
	a.wg.Go(func() {
		defer stopLAN()
		<-ctx.Done()
		a.mu.Lock()
		current, phase := a.pair.id == id, a.pair.Phase
		if current {
			a.node.SetGuest(nil)
		}
		a.mu.Unlock()
		switch {
		case current && phase == "show" && a.ctx.Err() == nil:
			a.setPair(id, func(s *pairState) {
				s.PairState = PairState{Phase: "failed", Text: "The code was not used in time.", Friend: s.Friend}
			})
		case current && phase == "done":
			sleep(a.ctx, lanStays)
		}
	})
	return nil
}

// ReadCode pairs with the device that shows a code. friend says which kind the
// user expects: mixing them up would give a friend everything.
func (a *App) ReadCode(text string, friend bool) error {
	code, err := pairing.Parse(text)
	if err != nil {
		return err
	}
	switch {
	case code.Friend && !friend:
		return errors.New("this code is of another person. Read it under People")
	case friend && !code.Friend:
		return errors.New("this code is for adding a device of one's own. Your friend has to show the one under People")
	case friend && !a.group.Certified():
		return errNoCard
	}
	if code.ID == a.Profile.ID {
		return errors.New("this is the code of this device; read it with the other one")
	}
	if !a.on("tor") && (!a.on("lan") || len(code.Addrs) == 0) {
		return errors.New("there is no way to reach the other device while Tor is off")
	}
	ctx, id := a.begin(joinLasts, PairState{Phase: "join", Text: "Connecting", Friend: friend})
	a.wg.Go(func() {
		ch, direct, err := a.visit(ctx, id, code)
		if err != nil {
			a.paired(id, pairing.Info{}, err)
			return
		}
		defer ch.Close()
		side, err := a.side(id, code.ID, code)
		if err != nil {
			a.paired(id, pairing.Info{}, err)
			return
		}
		them, err := side.Read(ctx, ch)
		a.paired(id, them, err)
		if err == nil && direct {
			// So that everything is there at once, without waiting for Tor.
			a.lan.Dial(a.ctx, code.ID, code.Addrs)
		}
	})
	return nil
}

var errNotShowing = errors.New("the other device is not showing this code any longer; make a new one")

// visit connects to the device that shows a code, directly if they are on the
// same network and otherwise through Tor.
func (a *App) visit(ctx context.Context, id int, code pairing.Code) (_ link.Channel, direct bool, err error) {
	say := func(text string) {
		a.setPair(id, func(s *pairState) { s.Text = text })
	}
	err = errors.New("cannot reach the other device")
	for try := 1; ; try++ {
		if a.on("lan") {
			if ch, e := a.lan.Visit(ctx, code.ID, code.Addrs); e == nil {
				return ch, true, nil
			} else if errors.Is(e, link.ErrRefused) {
				return nil, false, errNotShowing
			} else if !errors.Is(e, lan.ErrNoRoute) || !a.on("tor") {
				err = e
			}
		}
		a.mu.Lock()
		t, state := a.torReady, a.tor
		a.mu.Unlock()
		switch {
		case t != nil:
			say("Connecting through Tor. This often takes a minute")
			ch, e := a.node.Visit(ctx, t, code.ID)
			if e == nil {
				return ch, false, nil
			}
			if errors.Is(e, link.ErrRefused) {
				return nil, false, errNotShowing
			}
			a.log.Info("cannot reach the other device yet", "err", e)
			err = e
		case a.on("tor"):
			say(fmt.Sprintf("Waiting for Tor to start (%d%%)", state.Percent))
		case try == 3:
			return nil, false, err
		}
		if !sleep(ctx, 2*time.Second) {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				err = fmt.Errorf("it took too long. Is the other device still showing its code? (%w)", err)
			}
			return nil, false, err
		}
	}
}
