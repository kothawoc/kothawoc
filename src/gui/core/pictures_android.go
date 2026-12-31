package main

/*
#cgo CFLAGS: -O2
#cgo LDFLAGS: -lmediandk -landroid -lnativewindow
#include "pictures_android.h"
*/
import "C"

import (
	stdctx "context"
	"errors"
	"sync"
	"time"
	"unsafe"

	"personalsync/remote"
	"personalsync/screen"
)

// Android asks its user each time before it gives the screen, and gives it once. So
// all that show it share it, and it is kept for a while after the last, as a link
// that is lost can come back.
var ownScreen struct {
	sync.Mutex
	users int
	drop  bool // do not keep it
	late  *time.Timer
}

const ownScreenKept = 70 * time.Second // see screenWait in app/screen.go

func screenDo(action string) (state string, err error) {
	a, err := androidData{}.call(phoneRequest{Do: "screen", Action: action})
	return a.State, err
}

func openOwnScreen(ctx stdctx.Context, _ remote.Tokens) (screen.Source, error) {
	ownScreen.Lock()
	ownScreen.users++
	ownScreen.drop = false
	if ownScreen.late != nil {
		ownScreen.late.Stop()
	}
	ownScreen.Unlock()
	s := &ownPictures{done: make(chan struct{})}
	state, err := screenDo("ask")
	for err == nil && state == "asks" {
		select {
		case <-ctx.Done():
			err = errors.New("nobody allowed it on the phone, where Android asks for that")
		case <-time.After(200 * time.Millisecond):
			state, err = screenDo("state")
		}
	}
	if err == nil && state != "on" {
		err = errors.New("it was refused on the phone, where Android asks for that")
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// ownScreenOver tells that no device is wanted to see it any more.
func ownScreenOver() {
	ownScreen.Lock()
	defer ownScreen.Unlock()
	ownScreen.drop = true
	if ownScreen.users == 0 {
		screenDo("stop")
	}
}

type ownPictures struct {
	seen   C.int64_t
	pic    screen.Picture
	looked time.Time
	done   chan struct{}
	ended  sync.Once
	closed sync.Once
}

func (s *ownPictures) Grab() (screen.Picture, bool, error) {
	if time.Since(s.looked) > time.Second {
		s.looked = time.Now()
		if state, err := screenDo("state"); err != nil || state != "on" {
			s.ended.Do(func() { close(s.done) })
			return s.pic, false, errors.New("it was ended on the phone")
		}
	}
	var w, h C.int
	if C.sg_picture_size(s.seen, &w, &h) == 0 {
		return s.pic, false, nil
	}
	p := screen.Picture{W: int(w), H: int(h), Stride: 4 * int(w)}
	if n := p.Stride * p.H; n <= cap(s.pic.Pix) {
		p.Pix = s.pic.Pix[:n]
	} else {
		p.Pix = make([]byte, n)
	}
	n := C.sg_picture_copy((*C.uint8_t)(unsafe.Pointer(&p.Pix[0])), w, h)
	if n == 0 { // the phone was turned just now
		return s.pic, false, nil
	}
	s.seen, s.pic = n, p
	return p, true, nil
}

func (s *ownPictures) Done() <-chan struct{} { return s.done }

func (s *ownPictures) Close() error {
	s.closed.Do(func() {
		ownScreen.Lock()
		defer ownScreen.Unlock()
		if ownScreen.users--; ownScreen.users > 0 {
			return
		}
		if ownScreen.drop {
			screenDo("stop")
			return
		}
		ownScreen.late = time.AfterFunc(ownScreenKept, func() {
			ownScreen.Lock()
			defer ownScreen.Unlock()
			if ownScreen.users == 0 {
				screenDo("stop")
			}
		})
	})
	return nil
}
