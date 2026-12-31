package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

type portalCapture struct {
	*session
	q *queue

	mu    sync.Mutex
	zones []zone
	sides []string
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
	go func() {
		if err := e.run(); err != nil {
			slog.Debug("input capture", "err", err)
		}
		p.once.Do(func() { close(p.done) })
	}()
	go func() {
		<-p.done
		e.c.Close()
	}()
	return p, nil
}

func (p *portalCapture) Events() <-chan Captured { return p.q.out }

func (p *portalCapture) Watch(ctx context.Context, sides []string) error {
	p.mu.Lock()
	p.sides, p.away = sides, false
	p.mu.Unlock()
	if err := p.call("Disable"); err != nil {
		return err
	}
	if len(sides) == 0 {
		return nil
	}
	r, err := p.request(ctx, "GetZones", []any{p.path}, map[string]dbus.Variant{})
	if err != nil {
		return err
	}
	var zones []zone
	if err := r["zones"].Store(&zones); err != nil {
		return err
	}
	set, _ := r["zone_set"].Value().(uint32)
	p.mu.Lock()
	p.zones = zones
	p.mu.Unlock()
	all := barriers(zones, sides)
	l := []map[string]dbus.Variant{}
	for _, b := range all {
		l = append(l, map[string]dbus.Variant{
			"barrier_id": dbus.MakeVariant(b.id),
			"position":   dbus.MakeVariant(struct{ X1, Y1, X2, Y2 int32 }{b.x1, b.y1, b.x2, b.y2}),
		})
	}
	if r, err = p.request(ctx, "SetPointerBarriers", []any{p.path, l, set}, map[string]dbus.Variant{}); err != nil {
		return err
	}
	if failed, _ := r["failed_barriers"].Value().([]uint32); len(failed) > 0 && len(failed) == len(all) {
		return fmt.Errorf("the desktop does not allow the pointer to leave there")
	}
	return p.call("Enable")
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
			break // it was on its way when that ended
		}
		id, _ := o["barrier_id"].Value().(uint32)
		var at struct{ X, Y float64 }
		o["cursor_position"].Store(&at)
		p.away, p.number, p.side = true, number, ""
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
		if s.Name == captureCall+"Disabled" {
			p.later()
		}
	case captureCall + "ZonesChanged":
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

func (p *portalCapture) Release(at float64) error {
	p.mu.Lock()
	if !p.away {
		p.mu.Unlock()
		return nil
	}
	p.away = false
	left, top, right, bottom := bounds(p.zones)
	x, y := float64(left)+at*float64(right-left-1), float64(top)+at*float64(bottom-top-1)
	switch p.side {
	case SideLeft:
		x = float64(left + inside)
	case SideRight:
		x = float64(right - inside)
	case SideAbove:
		y = float64(top + inside)
	case SideBelow:
		y = float64(bottom - inside)
	}
	o := map[string]dbus.Variant{"activation_id": dbus.MakeVariant(p.number), "cursor_position": dbus.MakeVariant(struct{ X, Y float64 }{x, y})}
	p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return p.o.CallWithContext(ctx, captureCall+"Release", 0, p.path, o).Err
}
