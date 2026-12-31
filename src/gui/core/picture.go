package main

import "C"

import (
	"sync"
	"time"

	"personalsync/screen"
)

// The newest picture of another device's screen. The window is told that there is
// one, and takes it when it has time; older ones are left out. It is told again after a
// while, as nobody may have been looking then.
var picture struct {
	sync.Mutex
	p    screen.Picture
	told time.Time // zero once it is taken
}

func showScreen(p screen.Picture) {
	picture.Lock()
	picture.p = p
	tell := time.Since(picture.told) > time.Second
	if tell {
		picture.told = time.Now()
	}
	picture.Unlock()
	if tell {
		deliver([]byte(`{"event":"picture"}`))
	}
}

// newest takes the picture, or returns nothing if it was taken already.
func newest() screen.Picture {
	picture.Lock()
	defer picture.Unlock()
	p := picture.p
	picture.p, picture.told = screen.Picture{}, time.Time{}
	if p.Stride != 4*p.W {
		return screen.Picture{}
	}
	return p
}

// sg_picture returns the newest picture, four bytes for each point, or NULL if it
// was taken already. It is to be freed with sg_free.
//
//export sg_picture
func sg_picture(w, h *C.int) *C.char {
	var p screen.Picture
	if window != nil {
		x := window.Picture()
		p = screen.Picture{W: x.W, H: x.H, Stride: 4 * x.W, Pix: x.Pix}
	} else {
		p = newest()
	}
	if !p.Valid() || p.Stride != 4*p.W {
		return nil
	}
	*w, *h = C.int(p.W), C.int(p.H)
	return (*C.char)(C.CBytes(p.Pix))
}
