//go:build pipewire

// Package pipewire reads pictures of a screen that the desktop gives by way of
// PipeWire. It is only built with the tag pipewire, as it needs that library.
package pipewire

/*
#cgo CFLAGS: -O2
#cgo pkg-config: libpipewire-0.3
#include <stdlib.h>
#include "pipewire.h"
*/
import "C"

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Stream is a node of PipeWire that gives pictures.
type Stream struct{ c *C.cast }

func Open(remote *os.File, node uint32) (*Stream, error) {
	fd, err := unix.FcntlInt(remote.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return nil, err
	}
	c := C.cast_open(C.int(fd), C.uint32_t(node))
	if c == nil {
		return nil, errors.New("PipeWire does not work")
	}
	return &Stream{c}, nil
}

// ErrOver is returned when there will be no more pictures.
var ErrOver = errors.New("the desktop ended it")

// Newest returns the number and size of the newest picture; 0 if there is none yet.
func (s *Stream) Newest() (n int64, w, h int, err error) {
	var cw, ch C.int
	n = int64(C.cast_size(s.c, &cw, &ch))
	if n < 0 {
		return 0, 0, 0, ErrOver
	}
	return n, int(cw), int(ch), nil
}

// Copy puts the newest one into out, and returns its number. It is -1 if it has
// another size by now.
func (s *Stream) Copy(out []byte, w, h int) int64 {
	if w < 1 || h < 1 || len(out) < 4*w*h {
		return -1
	}
	return int64(C.cast_copy(s.c, (*C.uint8_t)(unsafe.Pointer(&out[0])), C.int(w), C.int(h)))
}

func (s *Stream) Close() { C.cast_close(s.c) }
