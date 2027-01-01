package remote

import (
	"context"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/xproto"
)

// xCapture looks where the pointer is. X11 has nothing that tells when it is
// pushed against an edge, short of an extension that this library lacks.
type xCapture struct {
	c      *xgb.Conn
	root   xproto.Window
	hidden xproto.Cursor
	q      *queue
	done   chan struct{}
	once   sync.Once
	wake   chan struct{}

	mu     sync.Mutex
	randr  bool // tells where the screens are
	zones  []zone
	home   zone // where the hidden pointer is kept
	sides  []string
	away   bool
	side   string
	armed  bool // the pointer was not at the edge since it came back
	lx, ly int16
	held   map[xproto.Keycode]bool
	layout Layout // may be missing
}

const (
	xLook  = 25 * time.Millisecond
	xSleep = 200 * time.Millisecond // when the mouse is not used
	xZones = 5 * time.Second        // for screens that are added or moved
)

func captureX() (_ Capture, err error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			c.Close()
		}
	}()
	s := xproto.Setup(c).DefaultScreen(c)
	p := &xCapture{c: c, root: s.Root, done: make(chan struct{}), wake: make(chan struct{}, 1), held: map[xproto.Keycode]bool{}}
	if err := extension(c, "RANDR"); err == nil {
		v, err := randr.QueryVersion(c, 1, 5).Reply()
		p.randr = err == nil && (v.MajorVersion > 1 || v.MinorVersion >= 5)
	}
	if err := p.readZones(); err != nil {
		return nil, err
	}
	pix, err := xproto.NewPixmapId(c)
	if err != nil {
		return nil, err
	}
	if p.hidden, err = xproto.NewCursorId(c); err != nil {
		return nil, err
	}
	xproto.CreatePixmap(c, 1, pix, xproto.Drawable(s.Root), 1, 1)
	gc, err := xproto.NewGcontextId(c)
	if err != nil {
		return nil, err
	}
	xproto.CreateGC(c, gc, xproto.Drawable(pix), xproto.GcForeground, []uint32{0})
	xproto.PolyFillRectangle(c, xproto.Drawable(pix), gc, []xproto.Rectangle{{Width: 1, Height: 1}})
	if err := xproto.CreateCursorChecked(c, p.hidden, pix, pix, 0, 0, 0, 0, 0, 0, 0, 0).Check(); err != nil {
		return nil, err
	}
	p.q = newQueue(p.done)
	go p.read()
	go p.look()
	return p, nil
}

func (p *xCapture) Events() <-chan Captured { return p.q.out }
func (p *xCapture) Done() <-chan struct{}   { return p.done }

func (p *xCapture) Close() error {
	p.once.Do(func() { close(p.done) })
	p.c.Close() // which lets go of everything
	return nil
}

func (p *xCapture) Watch(_ context.Context, sides []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.back(.5)
	p.sides, p.armed = sides, false
	select {
	case p.wake <- struct{}{}:
	default:
	}
	return nil
}

// readZones asks where the screens are. Without the extension they are one.
func (p *xCapture) readZones() error {
	var l []zone
	if p.randr {
		if r, err := randr.GetMonitors(p.c, p.root, true).Reply(); err == nil {
			for _, m := range r.Monitors {
				if m.Width > 0 && m.Height > 0 {
					l = append(l, zone{uint32(m.Width), uint32(m.Height), int32(m.X), int32(m.Y)})
				}
			}
		}
	}
	if len(l) == 0 {
		g, err := xproto.GetGeometry(p.c, xproto.Drawable(p.root)).Reply()
		if err != nil {
			return err
		}
		l = []zone{{uint32(g.Width), uint32(g.Height), 0, 0}}
	}
	p.mu.Lock()
	p.zones = l
	p.mu.Unlock()
	return nil
}

// look waits for the pointer to reach an edge.
func (p *xCapture) look() {
	var x, y int16
	moved, asked := time.Now(), time.Now()
	for {
		p.mu.Lock()
		on := len(p.sides) > 0 && !p.away
		p.mu.Unlock()
		wait := xLook
		if time.Since(moved) > 3*time.Second {
			wait = xSleep
		}
		if !on {
			wait = time.Hour
		}
		select {
		case <-p.done:
			return
		case <-p.wake:
			moved = time.Now()
			continue
		case <-time.After(wait):
		}
		if time.Since(asked) > xZones {
			p.readZones() // if it fails, so does what follows
			asked = time.Now()
		}
		r, err := xproto.QueryPointer(p.c, p.root).Reply()
		if err != nil {
			p.once.Do(func() { close(p.done) })
			return
		}
		if r.RootX != x || r.RootY != y {
			x, y, moved = r.RootX, r.RootY, time.Now()
		}
		p.mu.Lock()
		at := p.edge(x, y)
		if at == "" {
			p.armed = true
		} else if p.armed && !p.away && r.Mask&0x1f00 == 0 { // no button is held
			p.leave(at, x, y)
		}
		p.mu.Unlock()
	}
}

// edge tells which of the wanted edges the pointer is at.
func (p *xCapture) edge(x, y int16) string {
	left, top, right, bottom := bounds(p.zones)
	for _, s := range p.sides {
		if s == SideLeft && int32(x) <= left || s == SideRight && int32(x) >= right-1 || s == SideAbove && int32(y) <= top || s == SideBelow && int32(y) >= bottom-1 {
			return s
		}
	}
	return ""
}

func (p *xCapture) leave(side string, x, y int16) {
	const events = xproto.EventMaskPointerMotion | xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease
	g, err := xproto.GrabPointer(p.c, false, p.root, events, xproto.GrabModeAsync, xproto.GrabModeAsync, 0, p.hidden, 0).Reply()
	if err != nil || g.Status != xproto.GrabStatusSuccess {
		return // a menu is open, for example
	}
	k, err := xproto.GrabKeyboard(p.c, false, p.root, 0, xproto.GrabModeAsync, xproto.GrabModeAsync).Reply()
	if err != nil || k.Status != xproto.GrabStatusSuccess {
		xproto.UngrabPointer(p.c, 0)
		return
	}
	p.readLayout()
	p.away, p.side = true, side
	clear(p.held)
	p.lx, p.ly = x, y
	p.home = p.zones[0]
	for _, z := range p.zones {
		if int32(x) >= z.X && int32(y) >= z.Y && int32(x) < z.X+int32(z.W) && int32(y) < z.Y+int32(z.H) {
			p.home = z
		}
	}
	p.centre()
	left, top, right, bottom := bounds(p.zones)
	at := float64(int32(y)-top) / float64(max(1, bottom-top-1))
	if side == SideAbove || side == SideBelow {
		at = float64(int32(x)-left) / float64(max(1, right-left-1))
	}
	p.q.put(p.done, Captured{Side: side, At: at})
}

// centre keeps the hidden pointer away from the edges, where it could not move. It is
// the middle of one screen, as that of all of them may be on none.
func (p *xCapture) centre() {
	x, y := p.middle()
	xproto.WarpPointer(p.c, 0, p.root, 0, 0, 0, 0, x, y)
}

func (p *xCapture) middle() (x, y int16) {
	return int16(p.home.X + int32(p.home.W/2)), int16(p.home.Y + int32(p.home.H/2))
}

func (p *xCapture) Release(at float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.back(at)
	return nil
}

func (p *xCapture) back(at float64) {
	if !p.away {
		return
	}
	p.away, p.armed = false, false
	x, y := entry(p.zones, p.side, at)
	xproto.WarpPointer(p.c, 0, p.root, 0, 0, 0, 0, int16(x), int16(y))
	xproto.UngrabKeyboard(p.c, 0)
	xproto.UngrabPointerChecked(p.c, 0).Check()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// read passes on what is done while the pointer is away.
func (p *xCapture) read() {
	var kept xgb.Event // looked at, but not handled
	for {
		e := kept
		kept = nil
		if e == nil {
			var err error
			if e, err = p.c.WaitForEvent(); e == nil && err == nil {
				p.once.Do(func() { close(p.done) })
				return
			}
		}
		if r, ok := e.(xproto.KeyReleaseEvent); ok {
			// While a key repeats, each release is followed by a press at the same time.
			// On a busy computer that can take a little to arrive.
			for range 10 {
				if kept, _ = p.c.PollForEvent(); kept != nil {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			if n, ok := kept.(xproto.KeyPressEvent); ok && n.Detail == r.Detail && n.Time == r.Time {
				kept = nil
				continue
			}
		}
		p.mu.Lock()
		if p.away {
			if out, ok := p.event(e); ok {
				p.q.put(p.done, out)
			}
		}
		p.mu.Unlock()
	}
}

func (p *xCapture) event(e xgb.Event) (out Captured, ok bool) {
	button := func(b xproto.Button, down bool) (Captured, bool) {
		if b >= 4 && b <= 7 {
			s := [][]float64{{0, -step}, {0, step}, {-step, 0}, {step, 0}}[b-4]
			return Captured{Event: Event{Scroll: s}}, down
		}
		name := map[xproto.Button]string{1: "left", 2: "middle", 3: "right", 8: "back", 9: "forward"}[b]
		return Captured{Event: Event{Button: name, Down: down, Up: !down}}, name != ""
	}
	key := func(k xproto.Keycode, state uint16, down bool) (Captured, bool) {
		if down {
			p.held[k] = true
		} else {
			delete(p.held, k)
		}
		if h := p.held; down && k == 9 && (h[133] || h[134]) && (h[50] || h[62]) { // as KDE has it: Meta+Shift+Esc
			p.back(.5)
			return Captured{Back: true}, true
		}
		v := Event{Code: uint16(k) - 8, Down: down, Up: !down}
		if p.layout != nil && k > 8 {
			p.layout.Set(uint32(state&0xff), int(state>>13&3))
			v.Text, v.Dead = p.layout.Key(v.Code, down)
		}
		return Captured{Event: v}, k > 8
	}
	switch e := e.(type) {
	case xproto.MotionNotifyEvent:
		dx, dy := e.RootX-p.lx, e.RootY-p.ly
		p.lx, p.ly = e.RootX, e.RootY
		cx, cy := p.middle()
		if e.RootX == cx && e.RootY == cy {
			return out, false // put there by centre
		}
		if math.Abs(float64(e.RootX-cx)) > float64(p.home.W)/4 || math.Abs(float64(e.RootY-cy)) > float64(p.home.H)/4 {
			p.centre()
		}
		return Captured{Event: Event{Move: []float64{float64(dx), float64(dy)}}}, dx != 0 || dy != 0
	case xproto.ButtonPressEvent:
		return button(e.Detail, true)
	case xproto.ButtonReleaseEvent:
		return button(e.Detail, false)
	case xproto.KeyPressEvent:
		return key(e.Detail, e.State, true)
	case xproto.KeyReleaseEvent:
		return key(e.Detail, e.State, false)
	}
	return out, false
}

// readLayout asks for the keyboard layout, which can have changed. p.mu is held.
func (p *xCapture) readLayout() {
	if NewLayout == nil {
		return
	}
	a, err := xproto.InternAtom(p.c, true, uint16(len("_XKB_RULES_NAMES")), "_XKB_RULES_NAMES").Reply()
	if err != nil || a.Atom == 0 {
		return
	}
	r, err := xproto.GetProperty(p.c, false, p.root, a.Atom, xproto.AtomString, 0, 1024).Reply()
	if err != nil || len(r.Value) == 0 {
		return
	}
	if l, err := NewLayout("", strings.Split(string(r.Value), "\x00")); err == nil {
		if p.layout != nil {
			p.layout.Close()
		}
		p.layout = l
	}
}
