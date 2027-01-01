package clipboard

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"
)

// This is as much of the Wayland protocol as is needed for the clipboard: data
// control, which sway, Hyprland, KDE and others have for clipboard managers.
// GNOME has not, see x11.go. It was written from wayland.xml and the two versions of data
// control, ext-data-control-v1 and wlr-data-control-unstable-v1, which differ
// only in their names.

const (
	mostText    = 4 << 20
	pasteTime   = 5 * time.Second
	secretMime  = "x-kde-passwordManagerHint" // of password managers
	wlDisplay   = 1
	wlRegistry  = 2
	firstOwn    = 3
	wlMostBytes = 1 << 16
)

var (
	textMimes = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain"}
	managers  = []string{"ext_data_control_manager_v1", "zwlr_data_control_manager_v1"}
	native    = binary.NativeEndian
)

// wayland is a connection to the compositor.
type wayland struct {
	c       *net.UnixConn
	changed func()
	ready   chan struct{} // closed once the clipboard is known
	done    chan struct{}

	mu      sync.Mutex
	next    uint32 // free number for an object
	manager uint32
	device  uint32
	offers  map[uint32][]string // the types that each has
	now     uint32              // the offer on the clipboard, or 0
	mine    map[uint32]string   // what this program has put there
}

func dialWayland() (*wayland, error) {
	name := os.Getenv("WAYLAND_DISPLAY")
	if name == "" {
		return nil, ErrNone
	}
	if !filepath.IsAbs(name) {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			return nil, ErrNone
		}
		name = filepath.Join(dir, name)
	}
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		return nil, ErrNone
	}
	return &wayland{c: c, ready: make(chan struct{}), done: make(chan struct{}), next: firstOwn, offers: map[uint32][]string{}, mine: map[uint32]string{}}, nil
}

// openWayland connects, and returns once the clipboard is known.
func openWayland(changed func()) (*wayland, error) {
	w, err := dialWayland()
	if err != nil {
		return nil, err
	}
	w.changed = changed
	go w.run()
	select {
	case <-w.ready:
		return w, nil
	case <-w.done:
	case <-time.After(5 * time.Second):
		w.c.Close()
	}
	return nil, ErrNone
}

func (w *wayland) id() uint32 {
	w.next++
	return w.next - 1
}

// send sends a request. The caller has w.mu.
func (w *wayland) send(id, op uint32, file *os.File, args ...any) error {
	b := make([]byte, 8)
	for _, a := range args {
		switch a := a.(type) {
		case uint32:
			b = native.AppendUint32(b, a)
		case string:
			b = native.AppendUint32(b, uint32(len(a)+1))
			b = append(append(b, a...), 0)
			for len(b)%4 != 0 {
				b = append(b, 0)
			}
		}
	}
	native.PutUint32(b, id)
	native.PutUint32(b[4:], uint32(len(b))<<16|op)
	var rights []byte
	if file != nil {
		rights = syscall.UnixRights(int(file.Fd()))
	}
	_, _, err := w.c.WriteMsgUnix(b, rights, nil)
	return err
}

type wlArgs struct {
	b   []byte
	bad bool
}

func (a *wlArgs) u32() uint32 {
	if len(a.b) < 4 {
		a.bad = true
		return 0
	}
	v := native.Uint32(a.b)
	a.b = a.b[4:]
	return v
}

func (a *wlArgs) str() string {
	n := int(a.u32())
	full := (n + 3) &^ 3
	if n == 0 || full > len(a.b) {
		a.bad = a.bad || n != 0
		return ""
	}
	s := string(a.b[:n-1])
	a.b = a.b[full:]
	return s
}

// run handles what the compositor says, until the connection ends.
func (w *wayland) run() error {
	defer close(w.done)
	defer w.c.Close()
	w.mu.Lock()
	first := w.id()
	err := errors.Join(w.send(wlDisplay, 1, nil, uint32(wlRegistry)), w.send(wlDisplay, 0, nil, first))
	w.mu.Unlock()
	if err != nil {
		return err
	}
	var in []byte
	var files []*os.File
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	h := handling{first: first}
	for {
		for len(in) >= 8 {
			n := int(native.Uint32(in[4:]) >> 16)
			if n < 8 {
				return errors.New("wrong length")
			}
			if len(in) < n {
				break
			}
			file, err := w.handle(&h, native.Uint32(in), native.Uint32(in[4:])&0xffff, &wlArgs{b: in[8:n]}, &files)
			if file != nil {
				file.Close()
			}
			if err != nil {
				return err
			}
			in = in[n:]
		}
		b, oob := make([]byte, wlMostBytes), make([]byte, 1024)
		n, no, _, _, err := w.c.ReadMsgUnix(b, oob)
		ms, _ := syscall.ParseSocketControlMessage(oob[:no])
		for _, m := range ms {
			fds, _ := syscall.ParseUnixRights(&m)
			for _, fd := range fds {
				syscall.CloseOnExec(fd)
				files = append(files, os.NewFile(uintptr(fd), "clipboard"))
			}
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.EOF
		}
		in = append(in, b[:n]...)
	}
}

// handling is what only run knows.
type handling struct {
	first, second uint32 // answers that show that the compositor has said all
	seat, control uint32 // names in the registry
	kind          string // of control
}

// handle takes one event. It returns a file that it did not need.
func (w *wayland) handle(h *handling, id, op uint32, a *wlArgs, files *[]*os.File) (*os.File, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	text, own := w.mine[id]
	switch {
	case id == wlDisplay && op == 0:
		a.u32()
		a.u32()
		return nil, errors.New("Wayland: " + a.str())
	case id == wlRegistry && op == 0:
		name, kind := a.u32(), a.str()
		if kind == "wl_seat" && h.seat == 0 {
			h.seat = name
		}
		// The first of the managers is preferred.
		if i := slices.Index(managers, kind); i >= 0 && (h.kind == "" || i < slices.Index(managers, h.kind)) {
			h.control, h.kind = name, kind
		}
	case id == h.first && op == 0:
		if h.control == 0 || h.seat == 0 {
			return nil, ErrNone
		}
		seat := w.id()
		w.manager = w.id()
		w.device = w.id()
		h.second = w.id()
		return nil, errors.Join(
			w.send(wlRegistry, 0, nil, h.seat, "wl_seat", uint32(1), seat),
			w.send(wlRegistry, 0, nil, h.control, h.kind, uint32(1), w.manager),
			w.send(w.manager, 1, nil, w.device, seat),
			w.send(wlDisplay, 0, nil, h.second))
	case id == h.second && op == 0 && h.second != 0:
		close(w.ready)
	case id == w.device && w.device != 0:
		switch op {
		case 0: // an offer, whose types follow
			w.offers[a.u32()] = nil
		case 1: // it is on the clipboard now
			if w.now != 0 {
				delete(w.offers, w.now)
				w.send(w.now, 1, nil)
			}
			w.now = a.u32()
			select {
			case <-w.ready:
				if w.changed != nil {
					go w.changed()
				}
			default: // it was there before
			}
		case 2:
			return nil, errors.New("the clipboard is gone")
		case 3: // the primary selection, which is not shared
			if o := a.u32(); o != 0 && o != w.now {
				delete(w.offers, o)
				w.send(o, 1, nil)
			}
		}
	case own && op == 0: // somebody wants the text
		if len(*files) == 0 {
			return nil, errors.New("Wayland: a file is missing")
		}
		f := (*files)[0]
		*files = (*files)[1:]
		go func() {
			defer f.Close()
			f.SetWriteDeadline(time.Now().Add(pasteTime))
			io.WriteString(f, text)
		}()
	case own && op == 1: // something else was copied
		delete(w.mine, id)
		w.send(id, 1, nil)
	default:
		if l, ok := w.offers[id]; ok && op == 0 && len(l) < 100 {
			w.offers[id] = append(l, a.str())
		}
	}
	if a.bad {
		return nil, errors.New("Wayland: not understood")
	}
	return nil, nil
}

// get returns what is there as one of these types, the first if it can, or "". It
// is also "" if there is one of the types in not.
func (w *wayland) get(mimes, not []string, most int64) (string, error) {
	w.mu.Lock()
	types := w.offers[w.now]
	has := func(m string) bool { return slices.Contains(types, m) }
	i := slices.IndexFunc(mimes, has)
	if w.now == 0 || i < 0 || has(secretMime) || slices.ContainsFunc(not, has) {
		w.mu.Unlock()
		return "", nil
	}
	r, to, err := os.Pipe()
	if err != nil {
		w.mu.Unlock()
		return "", err
	}
	defer r.Close()
	err = w.send(w.now, 0, to, mimes[i])
	w.mu.Unlock()
	to.Close()
	if err != nil {
		return "", err
	}
	r.SetReadDeadline(time.Now().Add(pasteTime))
	b, err := io.ReadAll(io.LimitReader(r, most+1))
	if err == nil && int64(len(b)) > most {
		err = errors.New("what is on the clipboard is too large for that; send it as a file")
	}
	return string(b), err
}

func (w *wayland) set(what string, mimes []string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.id()
	w.mine[s] = what
	err := w.send(w.manager, 0, nil, s)
	for _, m := range mimes {
		err = errors.Join(err, w.send(s, 0, nil, m))
	}
	return errors.Join(err, w.send(w.device, 0, nil, s))
}

func (w *wayland) ended() <-chan struct{} { return w.done }

// desktop is one way to the clipboard.
type desktop interface {
	get(mimes, not []string, most int64) (string, error)
	set(what string, mimes []string) error
	ended() <-chan struct{}
}

// open is the connection that is used, if there is one. It has to stay, as a
// text is only there as long as its program.
var open struct {
	mu sync.Mutex
	d  desktop
	on func()
}

func current() (desktop, error) {
	open.mu.Lock()
	defer open.mu.Unlock()
	if open.d != nil {
		select {
		case <-open.d.ended():
			open.d = nil
		default:
			return open.d, nil
		}
	}
	changed := func() {
		open.mu.Lock()
		f := open.on
		open.mu.Unlock()
		if f != nil {
			f()
		}
	}
	if w, err := openWayland(changed); err == nil {
		open.d = w
		return w, nil
	}
	x, err := openX11(changed)
	if err != nil {
		return nil, err
	}
	open.d = x
	return x, nil
}

// watchDesktop waits until the connection ends, or ctx.
func watchDesktop(ctx context.Context, changed func()) {
	d, err := current()
	if err != nil {
		return
	}
	open.mu.Lock()
	open.on = changed
	open.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-d.ended():
	}
	open.mu.Lock()
	open.on = nil
	open.mu.Unlock()
}
