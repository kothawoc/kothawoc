// Package vp8 makes pictures of a screen small enough to send, and brings them
// back, with libvpx.
package vp8

/*
#cgo CFLAGS: -O3
#cgo LDFLAGS: -lvpx
#include "vp8.h"
*/
import "C"

import (
	"errors"
	"math"
	"runtime"
	"time"
	"unsafe"

	"personalsync/screen"
)

// Encoder makes one stream. It is not for several goroutines at once.
type Encoder struct {
	most   int // points on the longer side
	kbps   int
	e      *C.enc
	iw, ih int // of what comes in
	start  time.Time
	last   int64
	floor  int // the best quality for now; less is better
	more   int // coarser than usual, as pictures were too large lately
}

// NewEncoder makes one whose pictures have at most so many points on their longer
// side: larger ones are made smaller.
func NewEncoder(most, kbps int) *Encoder {
	return &Encoder{most: max(16, most), kbps: max(10, kbps), start: time.Now(), last: -1}
}

// Rate changes how much is sent, in 1000 bits per second.
func (e *Encoder) Rate(kbps int) {
	e.kbps = max(10, kbps)
}

const (
	best, worst = 4, 63 // quantizers
	step        = 12
)

// moving is the best quality for pictures that change, so that a difficult one
// after some easy ones is not far too large: libvpx only notices that afterwards.
func moving(kbps int) int {
	return max(best, min(52, int(52-12*math.Log2(float64(kbps)/300))))
}

// size is how large a picture is sent.
func size(w, h, most int) (int, int) {
	if l := max(w, h); l > most {
		w, h = max(1, w*most/l), max(1, h*most/l)
	}
	return w, h
}

// Encode returns the next piece of the stream. It is empty if this picture is left
// out. key asks for one that can be shown without any before it.
// still says that it is the same picture as before, to be sent better.
func (e *Encoder) Encode(p screen.Picture, key, still bool) (data []byte, isKey bool, err error) {
	if !p.Valid() {
		return nil, false, errors.New("bad picture")
	}
	if e.e == nil || p.W != e.iw || p.H != e.ih {
		e.Close()
		w, h := size(p.W, p.H, e.most)
		if e.e = C.enc_new(C.int(w), C.int(h), C.int(e.kbps), C.int(min(4, runtime.NumCPU()))); e.e == nil {
			return nil, false, errors.New("cannot compress pictures")
		}
		e.iw, e.ih, e.last = p.W, p.H, -1
	}
	now := max(e.last+1, time.Since(e.start).Milliseconds())
	took := int64(33)
	if e.last >= 0 {
		took = min(now-e.last, 200) // after a pause, not everything at once
	}
	e.last = now
	if still {
		e.floor = max(best, e.floor-step)
	} else {
		e.floor = min(56, moving(e.kbps)+e.more)
	}
	C.enc_rate(e.e, C.int(e.kbps), C.int(e.floor))
	k := C.int(0)
	if key {
		k = 1
	}
	n := C.enc_do(e.e, (*C.uint8_t)(unsafe.Pointer(&p.Pix[0])), C.int(p.W), C.int(p.H), C.int(p.Stride), C.int64_t(now), C.int(took), k)
	runtime.KeepAlive(p.Pix)
	if n < 0 {
		return nil, false, errors.New("cannot compress this picture")
	}
	if n == 0 {
		return nil, false, nil
	}
	if !still && !key {
		if budget := e.kbps * int(took) / 8; int(n) > 3*budget {
			e.more = min(worst, e.more+step)
		} else {
			e.more = max(0, e.more-1)
		}
	}
	return C.GoBytes(C.enc_data(e.e), n), C.enc_key(e.e) != 0, nil
}

// Sharp says whether the last picture was sent about as well as it can be. If
// not, sending it again makes it better.
func (e *Encoder) Sharp() bool { return e.e != nil && C.enc_quantizer(e.e) <= 12 }

func (e *Encoder) Close() {
	if e.e != nil {
		C.enc_free(e.e)
		e.e = nil
	}
}

// Decoder shows one stream. It is not for several goroutines at once.
type Decoder struct{ d *C.dec }

func NewDecoder() (*Decoder, error) {
	d := C.dec_new(C.int(min(4, runtime.NumCPU())))
	if d == nil {
		return nil, errors.New("cannot show pictures")
	}
	return &Decoder{d}, nil
}

const mostPoints = 4096 * 4096

// Decode returns the picture after the next piece of the stream. It is empty if
// there is nothing to show for it. After an error, a key picture is needed.
func (d *Decoder) Decode(data []byte) (screen.Picture, error) {
	if len(data) == 0 || len(data) > 1<<26 {
		return screen.Picture{}, errors.New("bad picture")
	}
	var w, h C.int
	switch C.dec_do(d.d, (*C.uint8_t)(unsafe.Pointer(&data[0])), C.int(len(data)), mostPoints, &w, &h) {
	case 0:
		return screen.Picture{}, nil
	case 1:
		p := screen.Picture{W: int(w), H: int(h), Stride: 4 * int(w), Pix: make([]byte, 4*int(w)*int(h))}
		C.dec_copy(d.d, (*C.uint8_t)(unsafe.Pointer(&p.Pix[0])))
		return p, nil
	}
	return screen.Picture{}, errors.New("bad picture")
}

func (d *Decoder) Close() {
	if d.d != nil {
		C.dec_free(d.d)
		d.d = nil
	}
}
