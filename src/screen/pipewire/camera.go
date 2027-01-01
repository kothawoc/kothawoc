//go:build pipewire

package pipewire

/*
#include <stdlib.h>
#include "camera.h"
*/
import "C"

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Camera is one for the other programs on this computer.
type Camera struct {
	c    *C.camera
	w, h int
	pix  []byte
}

// OpenCamera makes one. remote is a connection to PipeWire, or nil for the usual one.
func OpenCamera(remote *os.File, name, title string, w, h int) (*Camera, error) {
	fd := -1
	if remote != nil {
		var err error
		if fd, err = unix.FcntlInt(remote.Fd(), unix.F_DUPFD_CLOEXEC, 3); err != nil {
			return nil, err
		}
	}
	n, t := C.CString(name), C.CString(title)
	defer C.free(unsafe.Pointer(n))
	defer C.free(unsafe.Pointer(t))
	c := C.camera_open(C.int(fd), n, t, C.int(w), C.int(h))
	if c == nil {
		return nil, errors.New("PipeWire does not work")
	}
	return &Camera{c: c, w: w, h: h, pix: make([]byte, 2*w*h)}, nil
}

// Show sets the picture, which has 4 bytes a pixel, blue first.
func (c *Camera) Show(pix []byte, w, h, stride int) {
	if w < 1 || h < 1 || stride < 4*w || len(pix) < stride*(h-1)+4*w {
		return
	}
	C.camera_convert((*C.uint8_t)(unsafe.Pointer(&pix[0])), C.int(w), C.int(h), C.int(stride), (*C.uint8_t)(unsafe.Pointer(&c.pix[0])), C.int(c.w), C.int(c.h))
	C.camera_show(c.c, (*C.uint8_t)(unsafe.Pointer(&c.pix[0])))
}

// Used says whether a program looks at it.
func (c *Camera) Used() bool { return C.camera_state(c.c) > 0 }

func (c *Camera) Close() { C.camera_close(c.c) }
