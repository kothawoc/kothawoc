package remote

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

type xdisplay struct {
	c      *xgb.Conn
	first  xproto.Keycode
	per    int
	syms   []xproto.Keysym
	spare  xproto.Keycode // has no key of its own; for characters that are not in the layout
	shift  xproto.Keycode
	x, y   float64 // what is less than one point
	sx, sy float64 // and less than one step
	down   map[uint32]pressed
	w, h   uint16
	done   chan struct{}
	once   sync.Once
}

type pressed struct {
	code  xproto.Keycode
	shift bool
}

// step is how far one step of the wheel goes.
const step = 15

func openX() (_ Device, err error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			c.Close()
		}
	}()
	if err := extension(c, "XTEST"); err != nil {
		return nil, err
	}
	s := xproto.Setup(c)
	d := &xdisplay{c: c, first: s.MinKeycode, down: map[uint32]pressed{}, done: make(chan struct{})}
	d.w, d.h = s.DefaultScreen(c).WidthInPixels, s.DefaultScreen(c).HeightInPixels
	m, err := xproto.GetKeyboardMapping(c, s.MinKeycode, byte(s.MaxKeycode-s.MinKeycode+1)).Reply()
	if err != nil {
		return nil, err
	}
	d.per, d.syms = int(m.KeysymsPerKeycode), m.Keysyms
	if d.per < 1 {
		return nil, errors.New("no keyboard")
	}
	for i := len(d.syms)/d.per - 1; i >= 0 && d.spare == 0; i-- {
		empty := true
		for _, k := range d.syms[i*d.per : (i+1)*d.per] {
			empty = empty && k == 0
		}
		if empty {
			d.spare = d.first + xproto.Keycode(i)
		}
	}
	p, _ := d.find(mods["shift"])
	d.shift = p.code
	go func() { // also ends when it is closed here
		for {
			if e, err := c.WaitForEvent(); e == nil && err == nil {
				d.once.Do(func() { close(d.done) })
				return
			}
		}
	}()
	return d, nil
}

// find looks in the first group of the layout, without and with shift.
func (d *xdisplay) find(sym uint32) (pressed, bool) {
	for col := range min(2, d.per) {
		for i := 0; i < len(d.syms)/d.per; i++ {
			if uint32(d.syms[i*d.per+col]) == sym {
				return pressed{d.first + xproto.Keycode(i), col == 1}, true
			}
		}
	}
	return pressed{}, false
}

func (d *xdisplay) fake(kind, detail byte, x, y int16) error {
	return xtest.FakeInputChecked(d.c, kind, detail, 0, 0, x, y, 0).Check()
}

func (d *xdisplay) Move(x, y float64) error {
	x, y = x+d.x, y+d.y
	ix, iy := math.Trunc(x), math.Trunc(y)
	d.x, d.y = x-ix, y-iy
	if ix == 0 && iy == 0 {
		return nil
	}
	return d.fake(xproto.MotionNotify, 1, int16(ix), int16(iy)) // 1: relative
}

func (d *xdisplay) Scroll(x, y float64) error {
	d.sx, d.sy = d.sx+x, d.sy+y
	for _, a := range []struct {
		v          *float64
		less, more byte
	}{{&d.sy, 4, 5}, {&d.sx, 6, 7}} {
		for math.Abs(*a.v) >= step {
			b := a.more
			if *a.v < 0 {
				b = a.less
				*a.v += step
			} else {
				*a.v -= step
			}
			if err := errors.Join(d.fake(xproto.ButtonPress, b, 0, 0), d.fake(xproto.ButtonRelease, b, 0, 0)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *xdisplay) Button(b Button, down bool) error {
	kind := byte(xproto.ButtonRelease)
	if down {
		kind = xproto.ButtonPress
	}
	return d.fake(kind, map[Button]byte{Left: 1, Middle: 2, Right: 3, Back: 8, Forward: 9}[b], 0, 0)
}

// Code counts from 8 on X11.
func (d *xdisplay) Code(code uint16, down bool) error {
	kind := byte(xproto.KeyRelease)
	if down {
		kind = xproto.KeyPress
	}
	return d.fake(kind, byte(code+8), 0, 0)
}

func (d *xdisplay) Size() (w, h float64) { return float64(d.w), float64(d.h) }

func (d *xdisplay) Place(x, y float64) error {
	d.x, d.y = 0, 0
	return d.fake(xproto.MotionNotify, 0, int16(x), int16(y))
}

func (d *xdisplay) Key(sym uint32, down bool) error {
	if !down {
		p, ok := d.down[sym]
		if !ok {
			return nil
		}
		delete(d.down, sym)
		err := d.fake(xproto.KeyRelease, byte(p.code), 0, 0)
		if p.shift {
			err = errors.Join(err, d.fake(xproto.KeyRelease, byte(d.shift), 0, 0))
		}
		return err
	}
	p, ok := d.find(sym)
	if !ok {
		if d.spare == 0 {
			return nil // it cannot be typed here
		}
		p = pressed{code: d.spare}
		if err := xproto.ChangeKeyboardMappingChecked(d.c, 1, d.spare, 2, []xproto.Keysym{xproto.Keysym(sym), xproto.Keysym(sym)}).Check(); err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond) // programs must see that first
	}
	if p.shift {
		if err := d.fake(xproto.KeyPress, byte(d.shift), 0, 0); err != nil {
			return err
		}
	}
	d.down[sym] = p
	return d.fake(xproto.KeyPress, byte(p.code), 0, 0)
}

func (d *xdisplay) Done() <-chan struct{} { return d.done }

func (d *xdisplay) Close() error {
	for sym := range d.down {
		d.Key(sym, false)
	}
	if d.spare != 0 {
		xproto.ChangeKeyboardMappingChecked(d.c, 1, d.spare, 1, []xproto.Keysym{0}).Check()
	}
	d.c.Close()
	return nil
}

// extension gets one of X11 ready for a connection. The Init functions of xgb also
// write into tables that all connections read at any time, which can crash; those
// are for events of the extension, and we ask for none.
func extension(c *xgb.Conn, name string) error {
	r, err := xproto.QueryExtension(c, uint16(len(name)), name).Reply()
	if err != nil {
		return err
	}
	if !r.Present {
		return fmt.Errorf("this X server has no %s", name)
	}
	c.ExtLock.Lock()
	c.Extensions[name] = r.MajorOpcode
	c.ExtLock.Unlock()
	return nil
}
