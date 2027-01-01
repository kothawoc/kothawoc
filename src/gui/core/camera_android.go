package main

/*
#cgo CFLAGS: -O2
#include "camera_android.h"
*/
import "C"

import (
	stdctx "context"
	"errors"
	"sync"
	"time"
	"unsafe"

	"personalsync/screen"
)

func cameraDo(action string) (state string, err error) {
	a, err := androidData{}.call(phoneRequest{Do: "camera", Action: action})
	return a.State, err
}

// openOwnCamera switches it on. Android has to allow that before; see MainActivity.
func openOwnCamera(ctx stdctx.Context) (screen.Source, error) {
	s := &ownCamera{done: make(chan struct{})}
	// A picture of an earlier time must not be shown.
	var w, h C.int
	C.sg_camera_size(-1, &w, &h)
	if w > 0 {
		s.seen = C.sg_camera_copy((*C.uint8_t)(unsafe.Pointer(&make([]byte, 4*w*h)[0])), w, h)
	}
	state, err := cameraDo("open")
	for end := time.Now().Add(15 * time.Second); err == nil && state == "opening"; state, err = cameraDo("state") {
		if ctx.Err() != nil || time.Now().After(end) {
			err = errors.New("the camera does not answer")
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err == nil && state != "on" {
		err = errors.New("the camera cannot be used now")
	}
	if err != nil {
		cameraDo("stop")
		return nil, err
	}
	return s, nil
}

func turnCamera() error {
	_, err := cameraDo("turn")
	return err
}

type ownCamera struct {
	seen   C.int64_t
	pic    screen.Picture
	looked time.Time
	done   chan struct{}
	ended  sync.Once
}

func (s *ownCamera) Grab() (screen.Picture, bool, error) {
	if time.Since(s.looked) > time.Second {
		s.looked = time.Now()
		if state, err := cameraDo("state"); err != nil || state != "on" {
			s.ended.Do(func() { close(s.done) })
			return s.pic, false, errors.New("another app uses the camera")
		}
	}
	var w, h C.int
	if C.sg_camera_size(s.seen, &w, &h) == 0 {
		return s.pic, false, nil
	}
	p := screen.Picture{W: int(w), H: int(h), Stride: 4 * int(w)}
	if n := p.Stride * p.H; n <= cap(s.pic.Pix) {
		p.Pix = s.pic.Pix[:n]
	} else {
		p.Pix = make([]byte, n)
	}
	n := C.sg_camera_copy((*C.uint8_t)(unsafe.Pointer(&p.Pix[0])), w, h)
	if n == 0 { // the phone was turned just now
		return s.pic, false, nil
	}
	s.seen, s.pic = n, p
	return p, true, nil
}

func (s *ownCamera) Done() <-chan struct{} { return s.done }

func (s *ownCamera) Close() error {
	_, err := cameraDo("stop")
	return err
}
