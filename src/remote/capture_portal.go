package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

type portalCapture struct {
	*session
	q *queue

	watching sync.Mutex // one change of the edges at a time

	mu    sync.Mutex
	ei    *eiClient
	zones []zone
	set   uint32 // its number
	fresh bool   // zones are known, and have not changed
	on    bool
	// changed is when the edges were last set by this program.
	changed time.Time
	sides   []string
	// away is while the pointer has left the screen.
	away   bool
	number uint32 // of that time
	side   string
	again  *time.Timer // sets the edges again when the screens have changed
}

// zone is a screen.
type zone struct {
	W, H uint32
	X, Y int32
}

// barrier is an edge, with its number for the portal.
type barrier struct {
	id             uint32
	side           string
	x1, y1, x2, y2 int32
}

var sideNumbers = map[string]uint32{SideLeft: 1, SideRight: 2, SideAbove: 3, SideBelow: 4}

// barriers has the outer edges on the given sides. The number tells the side.
func barriers(zones []zone, sides []string) (l []barrier) {
	left, top, right, bottom := bounds(zones)
	for i, z := range zones {
		x2, y2 := z.X+int32(z.W), z.Y+int32(z.H)
		for _, s := range sides {
			b := barrier{id: uint32(i)*10 + sideNumbers[s], side: s, x1: z.X, y1: z.Y, x2: x2 - 1, y2: y2 - 1}
			switch {
			case s == SideLeft && z.X == left:
				b.x2 = b.x1
			case s == SideRight && x2 == right:
				b.x1, b.x2 = x2, x2
			case s == SideAbove && z.Y == top:
				b.y2 = b.y1
			case s == SideBelow && y2 == bottom:
				b.y1, b.y2 = y2, y2
			default:
				continue
			}
			l = append(l, b)
		}
	}
	return l
}

func nearest(sides []string, away map[string]float64) (best string) {
	for _, s := range sides {
		if best == "" || away[s] < away[best] {
			best = s
		}
	}
	return best
}

func bounds(zones []zone) (left, top, right, bottom int32) {
	for i, z := range zones {
		x2, y2 := z.X+int32(z.W), z.Y+int32(z.H)
		if i == 0 {
			left, top, right, bottom = z.X, z.Y, x2, y2
		}
		left, top, right, bottom = min(left, z.X), min(top, z.Y), max(right, x2), max(bottom, y2)
	}
	return
}

func capturePortal(ctx context.Context) (_ Capture, err error) {
	p := &portalCapture{}
	p.session, _, _, err = newSession(ctx, captureCall, map[string]dbus.Variant{"capabilities": dbus.MakeVariant(uint32(keyboard | pointer))}, p.signal)
	if errors.Is(err, ErrNone) {
		return nil, ErrNoCapture
	}
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			p.Close()
		}
	}()
	var fd dbus.UnixFD
	if err := p.o.CallWithContext(ctx, captureCall+"ConnectToEIS", 0, p.path, map[string]dbus.Variant{}).Store(&fd); err != nil {
		return nil, err
	}
	p.q = newQueue(p.done)
	e, err := newEI(os.NewFile(uintptr(fd), "ei"), func(e Event) {
		p.mu.Lock()
		away := p.away
		p.mu.Unlock()
		if away {
			p.q.put(p.done, Captured{Event: e})
		}
	})
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.ei = e
	p.mu.Unlock()
	go func() {
		if err := e.run(); err != nil {
			slog.Debug("input capture", "err", err)
		}
		p.once.Do(func() { close(p.done) })
	}()
	watching, stop := context.WithCancel(context.Background())
	go watchGroup(watching, e.setGroup)
	go func() {
		<-p.done
		stop()
		e.c.Close()
	}()
	return p, nil
}

func (p *portalCapture) Events() <-chan Captured { return p.q.out }

func (p *portalCapture) Watch(ctx context.Context, sides []string) error {
	p.watching.Lock()
	defer p.watching.Unlock()
	p.mu.Lock()
	p.sides, p.away = sides, false
	fresh := p.fresh
	p.mu.Unlock()
	if !fresh {
		if err := p.getZones(ctx); err != nil {
			return err
		}
	}
	if err := p.off(ctx); err != nil {
		return err
	}
	if len(sides) == 0 {
		return nil
	}
	p.mu.Lock()
	all := barriers(p.zones, sides)
	p.mu.Unlock()
	failed, err := p.setBarriers(ctx, all)
	if err != nil {
		return err
	}
	if failed > 0 && failed == len(all) {
		return fmt.Errorf("the desktop does not allow the pointer to leave there")
	}
	if err := p.call("Enable"); err != nil {
		return err
	}
	p.mu.Lock()
	p.on = true
	p.mu.Unlock()
	return nil
}

// off ends the watching of edges. In KDE's portal, Disable does nothing (6.3.5
// enables instead), but from then on nothing is told any more. So the pointer
// would be taken at the edge, and nobody could give it back. Without edges that
// cannot happen, and setting none really disables it there.
func (p *portalCapture) off(ctx context.Context) error {
	p.mu.Lock()
	on := p.on
	p.on, p.changed = false, time.Now()
	p.mu.Unlock()
	if !on {
		return nil
	}
	if _, err := p.setBarriers(ctx, nil); err != nil {
		// The screens have changed. KDE has disabled it then.
		if err = p.getZones(ctx); err == nil {
			_, err = p.setBarriers(ctx, nil)
		}
		if err != nil {
			p.Close() // that gives the pointer back in any case
			return err
		}
	}
	return p.call("Disable")
}

func (p *portalCapture) getZones(ctx context.Context) error {
	p.mu.Lock()
	p.fresh = true // unless they change from now on
	p.mu.Unlock()
	r, err := p.request(ctx, "GetZones", []any{p.path}, map[string]dbus.Variant{})
	var zones []zone
	if err == nil {
		err = r["zones"].Store(&zones)
	}
	set, _ := r["zone_set"].Value().(uint32)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		p.fresh = false
		return err
	}
	p.zones, p.set = zones, set
	return nil
}

func (p *portalCapture) setBarriers(ctx context.Context, all []barrier) (failed int, err error) {
	l := []map[string]dbus.Variant{}
	for _, b := range all {
		l = append(l, map[string]dbus.Variant{
			"barrier_id": dbus.MakeVariant(b.id),
			"position":   dbus.MakeVariant(struct{ X1, Y1, X2, Y2 int32 }{b.x1, b.y1, b.x2, b.y2}),
		})
	}
	p.mu.Lock()
	set := p.set
	p.mu.Unlock()
	r, err := p.request(ctx, "SetPointerBarriers", []any{p.path, l, set}, map[string]dbus.Variant{})
	if err != nil {
		p.mu.Lock()
		p.fresh = false
		p.mu.Unlock()
		return 0, err
	}
	no, _ := r["failed_barriers"].Value().([]uint32)
	return len(no), nil
}

func (p *portalCapture) signal(s *dbus.Signal) {
	o := map[string]dbus.Variant{}
	if len(s.Body) > 1 {
		o, _ = s.Body[1].(map[string]dbus.Variant)
	}
	number, _ := o["activation_id"].Value().(uint32)
	p.mu.Lock()
	var tell *Captured
	switch s.Name {
	case captureCall + "Activated":
		if len(p.sides) == 0 {
			// It was on its way when that ended. Nobody else would let go.
			go p.letGo(map[string]dbus.Variant{"activation_id": dbus.MakeVariant(number)})
			break
		}
		id, _ := o["barrier_id"].Value().(uint32)
		var at struct{ X, Y float64 }
		o["cursor_position"].Store(&at)
		p.away, p.number, p.side = true, number, ""
		if p.ei != nil {
			p.ei.begin()
		}
		for _, b := range barriers(p.zones, p.sides) {
			if b.id == id {
				p.side = b.side
			}
		}
		left, top, right, bottom := bounds(p.zones)
		if p.side == "" { // desktops need not say; then it is the nearest
			p.side = nearest(p.sides, map[string]float64{
				SideLeft: at.X - float64(left), SideRight: float64(right) - at.X, SideAbove: at.Y - float64(top), SideBelow: float64(bottom) - at.Y,
			})
		}
		f := (at.Y - float64(top)) / float64(max(1, bottom-top))
		if p.side == SideAbove || p.side == SideBelow {
			f = (at.X - float64(left)) / float64(max(1, right-left))
		}
		tell = &Captured{Side: p.side, At: min(1, max(0, f))}
	case captureCall + "Deactivated", captureCall + "Disabled":
		if p.away && (number == 0 || number == p.number) {
			tell = &Captured{Back: true}
			p.away = false
		}
		if s.Name == captureCall+"Disabled" && time.Since(p.changed) > 500*time.Millisecond { // else it is by this program
			p.later()
		}
	case captureCall + "ZonesChanged":
		p.fresh = false
		p.later()
	}
	p.mu.Unlock()
	if tell != nil && p.q != nil {
		p.q.put(p.done, *tell)
	}
}

// later sets the edges again, once, after a moment.
func (p *portalCapture) later() {
	if p.again != nil {
		p.again.Stop()
	}
	p.again = time.AfterFunc(time.Second, func() {
		p.mu.Lock()
		sides, away := p.sides, p.away
		if away {
			p.later()
		}
		p.mu.Unlock()
		if away || len(sides) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.Watch(ctx, sides); err != nil {
			slog.Warn("sharing the mouse", "err", err)
		}
	})
}

// entry is where the pointer comes back, at a part of a side. It is always on a screen:
// where they differ in size, a side has places without one.
func entry(zones []zone, side string, at float64) (x, y float64) {
	left, top, right, bottom := bounds(zones)
	x, y = float64(left)+at*float64(right-left-1), float64(top)+at*float64(bottom-top-1)
	switch side {
	case SideLeft:
		x = float64(left + inside)
	case SideRight:
		x = float64(right - inside)
	case SideAbove:
		y = float64(top + inside)
	case SideBelow:
		y = float64(bottom - inside)
	}
	bestX, bestY, best := x, y, math.Inf(1)
	for _, z := range zones {
		zx := min(max(x, float64(z.X)), float64(z.X+int32(z.W)-1))
		zy := min(max(y, float64(z.Y)), float64(z.Y+int32(z.H)-1))
		if d := math.Hypot(zx-x, zy-y); d < best {
			bestX, bestY, best = zx, zy, d
		}
	}
	return bestX, bestY
}

func (p *portalCapture) Release(at float64) error {
	p.mu.Lock()
	if !p.away {
		p.mu.Unlock()
		return nil
	}
	p.away = false
	x, y := entry(p.zones, p.side, at)
	o := map[string]dbus.Variant{"activation_id": dbus.MakeVariant(p.number), "cursor_position": dbus.MakeVariant(struct{ X, Y float64 }{x, y})}
	p.mu.Unlock()
	return p.letGo(o)
}

// letGo gives the pointer back. If that cannot be done, all of it ends, as a user
// without a pointer is worse.
func (p *portalCapture) letGo(o map[string]dbus.Variant) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := p.o.CallWithContext(ctx, captureCall+"Release", 0, p.path, o).Err
	if err != nil {
		p.Close()
	}
	return err
}
