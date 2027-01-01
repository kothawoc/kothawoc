package clipboard

import (
	"encoding/binary"
	"errors"
	"io"
	"log"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

// GNOME lets no clipboard managers in, but shares its clipboard with programs
// for X11, whether or not they have a window.

const x11Piece = 200_000 // what goes at once; a request can have 256 KB

// x11 is a connection to the X server of a Wayland desktop.
type x11 struct {
	c       *xgb.Conn
	win     xproto.Window
	changed func()
	done    chan struct{}

	clipboard, targets, incr, secret xproto.Atom

	getting  sync.Mutex // one at a time
	props    []xproto.Atom
	turn     int
	answers  chan xproto.SelectionNotifyEvent
	arrivals chan xproto.Atom // a property of win has a new value

	mu    sync.Mutex
	atoms map[string]xproto.Atom
	mine  string        // what this program has put there
	kinds []xproto.Atom // the types of that, none if it is not ours
	taken map[x11Prop]chan struct{}
}

// x11Prop is where a large content goes, piece by piece.
type x11Prop struct {
	win  xproto.Window
	prop xproto.Atom
}

func openX11(changed func()) (*x11, error) {
	// X11 desktops are left to Qt.
	if os.Getenv("WAYLAND_DISPLAY") == "" || os.Getenv("DISPLAY") == "" {
		return nil, ErrNone
	}
	xgb.Logger = log.New(io.Discard, "", 0)
	c, err := xgb.NewConn()
	if err != nil {
		return nil, ErrNone
	}
	x := &x11{c: c, changed: changed, done: make(chan struct{}), atoms: map[string]xproto.Atom{}, taken: map[x11Prop]chan struct{}{},
		answers: make(chan xproto.SelectionNotifyEvent, 20), arrivals: make(chan xproto.Atom, 1000)}
	if err := x.start(); err != nil {
		c.Close()
		return nil, err
	}
	go x.run()
	return x, nil
}

func (x *x11) start() error {
	if err := xfixes.Init(x.c); err != nil {
		return ErrNone
	}
	if _, err := xfixes.QueryVersion(x.c, 5, 0).Reply(); err != nil {
		return err
	}
	var err error
	for name, to := range map[string]*xproto.Atom{"CLIPBOARD": &x.clipboard, "TARGETS": &x.targets, "INCR": &x.incr, secretMime: &x.secret} {
		a, e := x.atom(name)
		*to, err = a, errors.Join(err, e)
	}
	// Several, so that a late answer is not taken for the next one.
	for _, name := range []string{"KOTHAWOC_0", "KOTHAWOC_1", "KOTHAWOC_2", "KOTHAWOC_3"} {
		a, e := x.atom(name)
		x.props, err = append(x.props, a), errors.Join(err, e)
	}
	if err != nil {
		return err
	}
	if x.win, err = xproto.NewWindowId(x.c); err != nil {
		return err
	}
	root := xproto.Setup(x.c).DefaultScreen(x.c).Root
	if err := xproto.CreateWindowChecked(x.c, 0, x.win, root, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0,
		xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check(); err != nil {
		return err
	}
	return xfixes.SelectSelectionInputChecked(x.c, x.win, x.clipboard, xfixes.SelectionEventMaskSetSelectionOwner).Check()
}

func (x *x11) atom(name string) (xproto.Atom, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if a, ok := x.atoms[name]; ok {
		return a, nil
	}
	r, err := xproto.InternAtom(x.c, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0, err
	}
	x.atoms[name] = r.Atom
	return r.Atom, nil
}

func (x *x11) ended() <-chan struct{} { return x.done }

// run handles what the server says, until the connection ends.
func (x *x11) run() {
	defer close(x.done)
	defer x.c.Close()
	for {
		e, err := x.c.WaitForEvent()
		if e == nil && err == nil {
			return
		}
		// Errors are about windows of others that are gone.
		switch e := e.(type) {
		case xproto.SelectionNotifyEvent:
			select {
			case x.answers <- e:
			default:
			}
		case xproto.PropertyNotifyEvent:
			if e.Window == x.win {
				if e.State == xproto.PropertyNewValue && slices.Contains(x.props, e.Atom) {
					select {
					case x.arrivals <- e.Atom:
					default:
					}
				}
			} else if e.State == xproto.PropertyDelete {
				x.mu.Lock()
				if t := x.taken[x11Prop{e.Window, e.Atom}]; t != nil {
					select {
					case t <- struct{}{}:
					default:
					}
				}
				x.mu.Unlock()
			}
		case xproto.SelectionClearEvent:
			x.mu.Lock()
			x.mine, x.kinds = "", nil
			x.mu.Unlock()
		case xproto.SelectionRequestEvent:
			x.give(e)
		case xfixes.SelectionNotifyEvent:
			if e.Owner != 0 && x.changed != nil {
				go x.changed()
			}
		}
	}
}

// give answers somebody who wants what this program has put there.
func (x *x11) give(e xproto.SelectionRequestEvent) {
	x.mu.Lock()
	what, kinds := x.mine, x.kinds
	x.mu.Unlock()
	if e.Property == 0 {
		e.Property = e.Target
	}
	to := x11Prop{e.Requestor, e.Property}
	answer := xproto.SelectionNotifyEvent{Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: e.Property}
	put := func(kind xproto.Atom, format byte, b []byte) {
		xproto.ChangeProperty(x.c, xproto.PropModeReplace, to.win, to.prop, kind, format, uint32(len(b)/int(format/8)), b)
	}
	number := func(n ...uint32) (b []byte) {
		for _, v := range n {
			b = binary.LittleEndian.AppendUint32(b, v) // what xgb asks the server for
		}
		return b
	}
	switch {
	case e.Target == x.targets && len(kinds) > 0:
		l := []uint32{uint32(x.targets)}
		for _, k := range kinds {
			l = append(l, uint32(k))
		}
		put(xproto.AtomAtom, 32, number(l...))
	case !slices.Contains(kinds, e.Target):
		answer.Property = 0 // refused
	case len(what) <= x11Piece:
		put(e.Target, 8, []byte(what))
	default:
		taken := make(chan struct{}, 1)
		x.mu.Lock()
		busy := x.taken[to] != nil
		if !busy {
			x.taken[to] = taken
		}
		x.mu.Unlock()
		if busy {
			answer.Property = 0
			break
		}
		xproto.ChangeWindowAttributes(x.c, to.win, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange})
		put(x.incr, 32, number(uint32(len(what))))
		go func() {
			defer func() {
				x.mu.Lock()
				delete(x.taken, to)
				x.mu.Unlock()
			}()
			for rest := what; ; {
				select {
				case <-taken:
				case <-x.done:
					return
				case <-time.After(pasteTime):
					return
				}
				n := min(len(rest), x11Piece)
				put(e.Target, 8, []byte(rest[:n])) // an empty one is the end
				if n == 0 {
					return
				}
				rest = rest[n:]
			}
		}()
	}
	xproto.SendEvent(x.c, false, e.Requestor, 0, string(answer.Bytes()))
}

// fetch returns what is there as one type, or nil if it is not there as that.
func (x *x11) fetch(kind xproto.Atom, most int64) ([]byte, error) {
	for len(x.answers) > 0 {
		<-x.answers
	}
	for len(x.arrivals) > 0 {
		<-x.arrivals
	}
	x.turn++
	prop := x.props[x.turn%len(x.props)]
	xproto.DeleteProperty(x.c, x.win, prop)
	xproto.ConvertSelection(x.c, x.win, x.clipboard, kind, prop, xproto.TimeCurrentTime)
	late := time.NewTimer(pasteTime)
	defer late.Stop()
	slow := errors.New("the program with the clipboard does not answer")
	for answered := false; !answered; {
		select {
		case a := <-x.answers:
			if a.Target != kind || a.Property != prop && a.Property != 0 {
				continue // a late one
			}
			if a.Property == 0 {
				return nil, nil
			}
			answered = true
		case <-late.C:
			return nil, slow
		case <-x.done:
			return nil, ErrNone
		}
	}
	tooLarge := errors.New("what is on the clipboard is too large for that; send it as a file")
	take := func() (*xproto.GetPropertyReply, error) {
		r, err := xproto.GetProperty(x.c, true, x.win, prop, xproto.GetPropertyTypeAny, 0, uint32(most/4+1)).Reply()
		if err == nil && (r.BytesAfter > 0 || int64(len(r.Value)) > most) {
			err = tooLarge
		}
		return r, err
	}
	for len(x.arrivals) > 0 { // that was the first
		<-x.arrivals
	}
	r, err := take()
	if err != nil || r.Type != x.incr {
		if err != nil {
			return nil, err
		}
		return r.Value, nil
	}
	// It comes in pieces, each after the one before was taken away.
	var all []byte
	for {
		late.Reset(pasteTime)
		select {
		case p := <-x.arrivals:
			if p != prop {
				continue
			}
		case <-late.C:
			return nil, slow
		case <-x.done:
			return nil, ErrNone
		}
		r, err := take()
		if err != nil {
			return nil, err
		}
		if r.Type == 0 {
			continue // taken already
		}
		if len(r.Value) == 0 {
			return all, nil
		}
		if all = append(all, r.Value...); int64(len(all)) > most {
			return nil, tooLarge
		}
	}
}

func (x *x11) get(mimes, not []string, most int64) (string, error) {
	x.mu.Lock()
	what, kinds := x.mine, x.kinds
	x.mu.Unlock()
	if len(kinds) > 0 { // it is from here
		has := func(m string) bool { a, err := x.atom(m); return err == nil && slices.Contains(kinds, a) }
		if slices.ContainsFunc(not, has) || !slices.ContainsFunc(mimes, has) {
			return "", nil
		}
		return what, nil
	}
	x.getting.Lock()
	defer x.getting.Unlock()
	b, err := x.fetch(x.targets, 1<<16)
	if err != nil {
		return "", err
	}
	var there []xproto.Atom
	for ; len(b) >= 4; b = b[4:] {
		there = append(there, xproto.Atom(binary.LittleEndian.Uint32(b)))
	}
	if slices.Contains(there, x.secret) {
		return "", nil
	}
	for _, m := range not {
		if a, err := x.atom(m); err != nil || slices.Contains(there, a) {
			return "", err
		}
	}
	for _, m := range mimes {
		a, err := x.atom(m)
		if err != nil {
			return "", err
		}
		if slices.Contains(there, a) {
			b, err := x.fetch(a, most)
			return string(b), err
		}
	}
	return "", nil
}

func (x *x11) set(what string, mimes []string) error {
	var kinds []xproto.Atom
	for _, m := range mimes {
		a, err := x.atom(m)
		if err != nil {
			return err
		}
		kinds = append(kinds, a)
	}
	x.mu.Lock()
	x.mine, x.kinds = what, kinds
	x.mu.Unlock()
	xproto.SetSelectionOwner(x.c, x.win, x.clipboard, xproto.TimeCurrentTime)
	r, err := xproto.GetSelectionOwner(x.c, x.clipboard).Reply()
	if err == nil && r.Owner != x.win {
		err = errors.New("the clipboard cannot be used")
	}
	return err
}
