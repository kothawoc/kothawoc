package screen

import (
	"bytes"
	"errors"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/shm"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
	"golang.org/x/sys/unix"
)

type xscreen struct {
	c     *xgb.Conn
	root  xproto.Drawable
	seg   shm.Seg // 0 without shared memory
	mem   []byte
	hands bool // the pointer can be read

	now, last Picture
	done      chan struct{}
	once      sync.Once
}

func openX() (_ Source, err error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, err
	}
	s := &xscreen{c: c, root: xproto.Drawable(xproto.Setup(c).DefaultScreen(c).Root), done: make(chan struct{})}
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	set := xproto.Setup(c)
	if d := set.DefaultScreen(c).RootDepth; d != 24 && d != 32 || set.ImageByteOrder != xproto.ImageOrderLSBFirst {
		return nil, errors.New("this kind of screen is not supported")
	}
	if xfixes.Init(c) == nil {
		_, err := xfixes.QueryVersion(c, 4, 0).Reply()
		s.hands = err == nil
	}
	if err := s.fit(); err != nil {
		return nil, err
	}
	go func() { // also ends when it is closed here
		for {
			if e, err := c.WaitForEvent(); e == nil && err == nil {
				s.once.Do(func() { close(s.done) })
				return
			}
		}
	}()
	return s, nil
}

// fit makes room for the screen as large as it is now.
func (s *xscreen) fit() error {
	g, err := xproto.GetGeometry(s.c, s.root).Reply()
	if err != nil {
		return err
	}
	w, h := int(g.Width), int(g.Height)
	if w == s.now.W && h == s.now.H {
		return nil
	}
	s.free()
	n := 4 * w * h
	s.now = Picture{W: w, H: h, Stride: 4 * w, Pix: make([]byte, n)}
	s.last = Picture{W: w, H: h, Stride: 4 * w, Pix: make([]byte, n)}
	if !s.now.Valid() {
		return errors.New("the screen is too large")
	}
	// Shared memory is much faster, but only works on the same computer.
	if shm.Init(s.c) != nil {
		return nil
	}
	id, err := unix.SysvShmGet(unix.IPC_PRIVATE, n, unix.IPC_CREAT|0o600)
	if err != nil {
		return nil
	}
	defer unix.SysvShmCtl(id, unix.IPC_RMID, nil) // goes when nobody uses it any more
	mem, err := unix.SysvShmAttach(id, 0, 0)
	if err != nil {
		return nil
	}
	seg, err := shm.NewSegId(s.c)
	if err == nil {
		err = shm.AttachChecked(s.c, seg, uint32(id), false).Check()
	}
	if err != nil {
		unix.SysvShmDetach(mem)
		return nil
	}
	s.seg, s.mem = seg, mem
	return nil
}

func (s *xscreen) free() {
	if s.mem != nil {
		shm.Detach(s.c, s.seg)
		unix.SysvShmDetach(s.mem)
		s.seg, s.mem = 0, nil
	}
}

func (s *xscreen) Grab() (Picture, bool, error) {
	if err := s.fit(); err != nil {
		return Picture{}, false, err
	}
	s.now, s.last = s.last, s.now
	p := s.now
	if s.mem != nil {
		if _, err := shm.GetImage(s.c, s.root, 0, 0, uint16(p.W), uint16(p.H), 0xffffffff, xproto.ImageFormatZPixmap, s.seg, 0).Reply(); err != nil {
			return Picture{}, false, err
		}
		copy(p.Pix, s.mem)
	} else {
		r, err := xproto.GetImage(s.c, xproto.ImageFormatZPixmap, s.root, 0, 0, uint16(p.W), uint16(p.H), 0xffffffff).Reply()
		if err != nil {
			return Picture{}, false, err
		}
		if len(r.Data) < len(p.Pix) {
			return Picture{}, false, errors.New("this kind of screen is not supported")
		}
		copy(p.Pix, r.Data)
	}
	s.drawPointer(p)
	return p, !bytes.Equal(p.Pix, s.last.Pix), nil
}

// drawPointer adds the mouse pointer, which is not in the picture.
func (s *xscreen) drawPointer(p Picture) {
	if !s.hands {
		return
	}
	r, err := xfixes.GetCursorImage(s.c).Reply()
	if err != nil || len(r.CursorImage) < int(r.Width)*int(r.Height) {
		return
	}
	left, top := int(r.X)-int(r.Xhot), int(r.Y)-int(r.Yhot)
	for y := range int(r.Height) {
		for x := range int(r.Width) {
			px, py := left+x, top+y
			if px < 0 || py < 0 || px >= p.W || py >= p.H {
				continue
			}
			c := r.CursorImage[y*int(r.Width)+x] // its colours are already multiplied by a
			a := c >> 24
			d := p.Pix[py*p.Stride+4*px:][:3]
			for i := range d {
				d[i] = byte(min(255, c>>(8*i)&255+uint32(d[i])*(255-a)/255))
			}
		}
	}
}

func (s *xscreen) Done() <-chan struct{} { return s.done }

func (s *xscreen) Close() error {
	s.free()
	s.c.Close()
	return nil
}
