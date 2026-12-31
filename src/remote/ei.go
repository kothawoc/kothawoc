package remote

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
)

// This is as much of the EI protocol, version 1, as is needed to receive input
// events from a Wayland desktop. It was written from proto/protocol.xml of libei
// (MIT, Red Hat).

type eiClient struct {
	c    *net.UnixConn
	in   []byte // read, but not used
	emit func(Event)

	mu      sync.Mutex
	objects map[uint64]string // the interface of each
	caps    uint64            // of the seat
	fds     []int             // that came, and were not used
	layout  Layout            // may be missing
	group   int               // which of several counts, if the desktop tells it apart from the keys
}

const eiMost = 1 << 20 // bytes in a message

var eiNative = binary.NativeEndian

// newEI takes over the connection.
func newEI(f *os.File, emit func(Event)) (*eiClient, error) {
	defer f.Close()
	c, err := net.FileConn(f)
	if err != nil {
		return nil, err
	}
	u, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, errors.New("not a socket")
	}
	return &eiClient{c: u, emit: emit, objects: map[uint64]string{0: "ei_handshake"}}, nil
}

func (e *eiClient) send(id uint64, op uint32, args ...any) error {
	b := make([]byte, 16)
	for _, a := range args {
		switch a := a.(type) {
		case uint32:
			b = eiNative.AppendUint32(b, a)
		case uint64:
			b = eiNative.AppendUint64(b, a)
		case string: // its length counts the zero at the end, but not what fills it up
			b = eiNative.AppendUint32(b, uint32(len(a)+1))
			b = append(append(b, a...), 0)
			for len(b)%4 != 0 {
				b = append(b, 0)
			}
		}
	}
	eiNative.PutUint64(b, id)
	eiNative.PutUint32(b[8:], uint32(len(b)))
	eiNative.PutUint32(b[12:], op)
	_, err := e.c.Write(b)
	return err
}

// next reads a message. Only keymaps have a file.
func (e *eiClient) next() (id uint64, op uint32, body []byte, err error) {
	for {
		if len(e.in) >= 16 {
			n := int(eiNative.Uint32(e.in[8:]))
			if n < 16 || n > eiMost {
				return 0, 0, nil, errors.New("wrong length")
			}
			if len(e.in) >= n {
				m := e.in[:n]
				e.in = e.in[n:]
				return eiNative.Uint64(m), eiNative.Uint32(m[12:]), m[16:], nil
			}
		}
		b, oob := make([]byte, 8192), make([]byte, 256)
		n, no, _, _, err := e.c.ReadMsgUnix(b, oob)
		if no > 0 {
			ms, _ := syscall.ParseSocketControlMessage(oob[:no])
			for _, m := range ms {
				fds, _ := syscall.ParseUnixRights(&m)
				e.fds = append(e.fds, fds...)
			}
		}
		if err != nil {
			return 0, 0, nil, err
		}
		if n == 0 {
			return 0, 0, nil, io.EOF
		}
		e.in = append(e.in, b[:n]...)
	}
}

// args reads the arguments of a message one by one.
type args struct {
	b   []byte
	bad bool
}

func (a *args) take(n int) []byte {
	if n < 0 || n > len(a.b) {
		a.bad = true
		return make([]byte, 8)
	}
	b := a.b[:n]
	a.b = a.b[n:]
	return b
}
func (a *args) u32() uint32  { return eiNative.Uint32(a.take(4)) }
func (a *args) u64() uint64  { return eiNative.Uint64(a.take(8)) }
func (a *args) f32() float64 { return float64(math.Float32frombits(a.u32())) }
func (a *args) str() string {
	n := int(a.u32())
	if n == 0 || n > len(a.b) {
		a.bad = a.bad || n != 0
		return ""
	}
	return string(a.take((n + 3) &^ 3)[:n-1])
}

// run handles messages until the connection ends.
func (e *eiClient) run() error {
	defer func() {
		e.c.Close()
		for _, fd := range e.fds {
			syscall.Close(fd)
		}
		e.setLayout(nil)
	}()
	for {
		id, op, body, err := e.next()
		if err != nil {
			return err
		}
		a := &args{b: body}
		if err := e.handle(id, op, a); err != nil {
			return err
		}
		if a.bad {
			return fmt.Errorf("message %d of %s cannot be read", op, e.objects[id])
		}
	}
}

func (e *eiClient) handle(id uint64, op uint32, a *args) error {
	kind := e.objects[id]
	if op == 0 {
		switch kind { // destroyed
		case "ei_pointer", "ei_scroll", "ei_button", "ei_keyboard", "ei_device", "ei_seat":
			delete(e.objects, id)
			return nil
		}
	}
	switch kind {
	case "ei_handshake":
		switch op {
		case 0:
			err := errors.Join(e.send(0, 0, uint32(1)), e.send(0, 2, uint32(1)), e.send(0, 3, "PersonalSync")) // 1: to receive
			for _, k := range []string{"ei_connection", "ei_callback", "ei_pingpong", "ei_seat", "ei_device", "ei_pointer", "ei_scroll", "ei_button", "ei_keyboard"} {
				err = errors.Join(err, e.send(0, 4, k, uint32(1)))
			}
			return errors.Join(err, e.send(0, 1))
		case 2:
			a.u32()
			delete(e.objects, 0)
			e.objects[a.u64()] = "ei_connection"
		}
	case "ei_connection":
		switch op {
		case 0:
			a.u32()
			a.u32()
			return fmt.Errorf("the desktop ended it: %s", a.str())
		case 1:
			e.objects[a.u64()] = "ei_seat"
		case 3:
			return e.send(a.u64(), 0, uint64(0))
		}
	case "ei_seat":
		switch op {
		case 2:
			mask := a.u64()
			switch a.str() {
			case "ei_pointer", "ei_scroll", "ei_button", "ei_keyboard":
				e.caps |= mask
			}
		case 3:
			return e.send(id, 1, e.caps)
		case 4:
			e.objects[a.u64()] = "ei_device"
		}
	case "ei_device":
		if op == 5 {
			o := a.u64()
			e.objects[o] = a.str()
		}
	case "ei_pointer":
		if op == 1 {
			x, y := a.f32(), a.f32()
			e.emit(Event{Move: []float64{x, y}})
		}
	case "ei_scroll":
		switch op {
		case 1:
			x, y := a.f32(), a.f32()
			e.emit(Event{Scroll: []float64{x, y}})
		case 2: // 120 is a step of the wheel
			x, y := float64(int32(a.u32())), float64(int32(a.u32()))
			e.emit(Event{Scroll: []float64{x * step / 120, y * step / 120}})
		}
	case "ei_button":
		if op == 1 {
			name, down := buttonName(int32(a.u32())), a.u32() == 1
			if name != "" {
				e.emit(Event{Button: name, Down: down, Up: !down})
			}
		}
	case "ei_keyboard":
		switch op {
		case 1:
			kind, size := a.u32(), a.u32()
			e.keymap(kind, size)
		case 2:
			code, down := a.u32(), a.u32() == 1
			if code > 0 && code <= mostCode {
				v := Event{Code: uint16(code), Down: down, Up: !down}
				if l := e.getLayout(); l != nil {
					v.Text, v.Dead = l.Key(v.Code, down)
				}
				e.emit(v)
			}
		case 3: // not from every desktop
			a.u32()
			mods, group := a.u32()|a.u32()|a.u32(), a.u32()
			if l := e.getLayout(); l != nil && !a.bad {
				l.Set(mods, int(min(group, 3)))
			}
		}
	}
	return nil
}

// keymap reads the keyboard layout. Without it keys still have their place.
func (e *eiClient) keymap(kind, size uint32) {
	if len(e.fds) == 0 {
		return
	}
	f := os.NewFile(uintptr(e.fds[0]), "keymap")
	e.fds = e.fds[1:]
	defer f.Close()
	if NewLayout == nil || kind != 1 || size == 0 || size > eiMost {
		return
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(io.NewSectionReader(f, 0, int64(size)), b); err != nil {
		return
	}
	if l, err := NewLayout(strings.TrimRight(string(b), "\x00"), nil); err == nil {
		e.setLayout(l)
	}
}

func (e *eiClient) getLayout() Layout {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.layout
}

func (e *eiClient) setLayout(l Layout) {
	e.mu.Lock()
	old := e.layout
	e.layout = l
	if l != nil && e.group > 0 {
		l.Group(e.group)
	}
	e.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

func (e *eiClient) setGroup(n int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.group = min(n, 3); e.layout != nil {
		e.layout.Group(e.group)
	}
}

// begin is called when the pointer leaves: nothing is held then.
func (e *eiClient) begin() {
	if l := e.getLayout(); l != nil {
		l.Reset()
	}
}
