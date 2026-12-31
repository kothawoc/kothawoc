package remote

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"personalsync/vault"
)

// AppID is the name of the program's desktop file.
const AppID = "personalsync"

const (
	portalName  = "org.freedesktop.portal.Desktop"
	portalPath  = "/org/freedesktop/portal/desktop"
	desktopCall = "org.freedesktop.portal.RemoteDesktop."
	captureCall = "org.freedesktop.portal.InputCapture."

	keyboard, pointer = 1, 2 // kinds of device
)

// Media keys go as codes of the kernel, as they are not in every layout.
var codes = map[uint32]int32{keyQuieter: 114, keyMute: 113, keyLouder: 115, keyPlay: 164, keyPrevious: 165, keyNext: 163}

// session is one with the desktop's portal.
type session struct {
	c     *dbus.Conn
	o     dbus.BusObject
	iface string // with a dot at the end
	path  dbus.ObjectPath
	// other gets the signals of the session, apart from Closed.
	other func(*dbus.Signal)

	mu      sync.Mutex
	waiting map[string]chan *dbus.Signal // by the token of a request
	done    chan struct{}
	once    sync.Once
}

type portal struct {
	*session
	screen func() (w, h float64)
	flips  bool
	at     [2]float64 // where Place has put the pointer, and when
	placed time.Time
}

// ErrRefused means that the user said no.
var ErrRefused = errors.New("it was not allowed on that computer")

// newSession asks for a session. The result of CreateSession comes with it.
func newSession(ctx context.Context, iface string, o map[string]dbus.Variant, other func(*dbus.Signal)) (_ *session, version uint32, r map[string]dbus.Variant, err error) {
	if !vault.HasSession() {
		return nil, 0, nil, ErrNone
	}
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, 0, nil, ErrNone
	}
	p := &session{c: c, o: c.Object(portalName, portalPath), iface: iface, other: other, waiting: map[string]chan *dbus.Signal{}, done: make(chan struct{})}
	defer func() {
		if err != nil {
			p.Close()
		}
	}()
	// The question should have this program's name, and not that of the terminal it
	// was started from. It only works if the program is installed.
	if err := p.o.CallWithContext(ctx, "org.freedesktop.host.portal.Registry.Register", 0, AppID, map[string]dbus.Variant{}).Err; err != nil {
		slog.Debug("no name for the portal", "err", err)
	}
	v, err := p.o.GetProperty(iface + "version")
	version, ok := v.Value().(uint32)
	if err != nil || !ok {
		return nil, 0, nil, ErrNone
	}
	for _, m := range [][]dbus.MatchOption{
		{dbus.WithMatchInterface("org.freedesktop.portal.Request"), dbus.WithMatchMember("Response")},
		{dbus.WithMatchInterface("org.freedesktop.portal.Session"), dbus.WithMatchMember("Closed")},
		{dbus.WithMatchInterface(strings.TrimSuffix(iface, "."))},
	} {
		if err := c.AddMatchSignalContext(ctx, append(m, dbus.WithMatchSender(portalName))...); err != nil {
			return nil, 0, nil, err
		}
	}
	signals := make(chan *dbus.Signal, 100)
	c.Signal(signals)
	name := token()
	go p.watch(signals, name)
	o["session_handle_token"] = dbus.MakeVariant(name)
	var args []any
	if iface == captureCall {
		args = []any{""} // no window of ours
	}
	if r, err = p.request(ctx, "CreateSession", args, o); err != nil {
		return nil, 0, nil, err
	}
	switch h := r["session_handle"].Value().(type) { // a string, for historical reasons
	case string:
		p.path = dbus.ObjectPath(h)
	case dbus.ObjectPath:
		p.path = h
	}
	if !p.path.IsValid() {
		return nil, 0, nil, errors.New("the desktop gave no session")
	}
	return p, version, r, nil
}

func openPortal(ctx context.Context, t Tokens, screen func() (w, h float64)) (_ Device, err error) {
	s, version, _, err := newSession(ctx, desktopCall, map[string]dbus.Variant{}, nil)
	if err != nil {
		return nil, err
	}
	p := &portal{session: s, screen: screen, flips: flips(ctx, s.c)}
	defer func() {
		if err != nil {
			p.Close()
		}
	}()
	o := map[string]dbus.Variant{"types": dbus.MakeVariant(uint32(keyboard | pointer))}
	if version >= 2 {
		o["persist_mode"] = dbus.MakeVariant(uint32(2)) // until it is taken back
		if old := t.Load(); old != "" {
			o["restore_token"] = dbus.MakeVariant(old)
		}
	}
	if _, err := p.request(ctx, "SelectDevices", []any{p.path}, o); err != nil {
		return nil, err
	}
	r, err := p.request(ctx, "Start", []any{p.path, ""}, map[string]dbus.Variant{})
	if err != nil {
		return nil, err
	}
	next, _ := r["restore_token"].Value().(string)
	t.Save(next) // each is good for one time
	if got, _ := r["devices"].Value().(uint32); got&(keyboard|pointer) == 0 {
		return nil, ErrRefused
	}
	return p, nil
}

func token() string { return "personalsync" + strings.ToLower(rand.Text()) }

// request calls a method that answers later, with a signal.
func (p *session) request(ctx context.Context, method string, args []any, options map[string]dbus.Variant) (map[string]dbus.Variant, error) {
	name, answer := token(), make(chan *dbus.Signal, 1)
	options["handle_token"] = dbus.MakeVariant(name)
	p.mu.Lock()
	p.waiting[name] = answer
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.waiting, name)
		p.mu.Unlock()
	}()
	if method == "SetPointerBarriers" { // the only one with options in the middle
		args = append([]any{args[0], options}, args[1:]...)
	} else {
		args = append(args, options)
	}
	var handle dbus.ObjectPath
	if err := p.o.CallWithContext(ctx, p.iface+method, 0, args...).Store(&handle); err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	select {
	case <-ctx.Done():
		p.c.Object(portalName, handle).Call("org.freedesktop.portal.Request.Close", 0) // takes the question away
		return nil, ctx.Err()
	case <-p.done:
		return nil, errors.New("the desktop has ended it")
	case s := <-answer:
		var code uint32
		var result map[string]dbus.Variant
		if err := dbus.Store(s.Body, &code, &result); err != nil {
			return nil, err
		}
		if code == 1 {
			return nil, ErrRefused
		}
		if code != 0 {
			return nil, fmt.Errorf("%s: the desktop ended it", method)
		}
		return result, nil
	}
}

// watch passes on signals until the session is closed.
func (p *session) watch(signals <-chan *dbus.Signal, name string) {
	defer p.once.Do(func() { close(p.done) })
	for s := range signals {
		last := string(s.Path[strings.LastIndexByte(string(s.Path), '/')+1:])
		switch {
		case s.Name == "org.freedesktop.portal.Request.Response":
			p.mu.Lock()
			w := p.waiting[last]
			delete(p.waiting, last)
			p.mu.Unlock()
			if w != nil {
				w <- s
			}
		case s.Name == "org.freedesktop.portal.Session.Closed":
			if last == name {
				return
			}
		case p.other != nil && strings.HasPrefix(s.Name, p.iface):
			p.other(s)
		}
	}
}

func (p *session) call(method string, args ...any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args = append([]any{p.path, map[string]dbus.Variant{}}, args...)
	return p.o.CallWithContext(ctx, p.iface+method, 0, args...).Err
}

func state(down bool) uint32 {
	if down {
		return 1
	}
	return 0
}

func (p *portal) Move(x, y float64) error {
	p.placed = time.Time{}
	return p.call("NotifyPointerMotion", x, y)
}
func (p *portal) Scroll(x, y float64) error {
	if p.flips {
		y = -y
	}
	return p.call("NotifyPointerAxis", x, y)
}

// flips tells whether this is a KDE that scrolls up when it is told to scroll
// down. Its portal does so up to at least 6.8.4, for NotifyPointerAxis only. The
// code for what comes next does not.
func flips(ctx context.Context, c *dbus.Conn) bool {
	var info string
	if err := c.Object("org.kde.KWin", "/KWin").CallWithContext(ctx, "org.kde.KWin.supportInformation", dbus.FlagNoAutoStart).Store(&info); err != nil {
		return false
	}
	return flipsVersion(info)
}

func flipsVersion(info string) bool {
	_, v, found := strings.Cut(info, "KWin version: ")
	var major, minor int
	if n, _ := fmt.Sscanf(v, "%d.%d", &major, &minor); !found || n != 2 {
		return false
	}
	return major < 6 || major == 6 && minor < 9
}

func (p *portal) Button(b Button, down bool) error {
	return p.call("NotifyPointerButton", buttonCodes[b], state(down))
}

func (p *portal) Key(sym uint32, down bool) error {
	if c := codes[sym]; c != 0 {
		return p.call("NotifyKeyboardKeycode", c, state(down))
	}
	return p.call("NotifyKeyboardKeysym", int32(sym), state(down))
}

func (p *portal) Code(code uint16, down bool) error {
	return p.call("NotifyKeyboardKeycode", int32(code), state(down))
}

// Place goes by way of a corner, as nobody tells where the pointer is. The lower
// right one is where desktops are least likely to react to that.
// While it goes on moving, its place is known.
func (p *portal) Place(x, y float64) error {
	old, since := p.at, time.Since(p.placed)
	p.at, p.placed = [2]float64{x, y}, time.Now()
	if since < 700*time.Millisecond {
		return p.call("NotifyPointerMotion", x-old[0], y-old[1])
	}
	w, h := p.Size()
	for range 2 {
		if err := p.call("NotifyPointerMotion", float64(mostMove), float64(mostMove)); err != nil {
			return err
		}
	}
	return p.call("NotifyPointerMotion", min(0, x-w+1), min(0, y-h+1))
}

func (p *portal) Size() (w, h float64) {
	if p.screen != nil {
		if w, h = p.screen(); w > 0 && h > 0 {
			return w, h
		}
	}
	return 1920, 1080
}

func (p *session) Done() <-chan struct{} { return p.done }

func (p *session) Close() error {
	if p.path != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		p.c.Object(portalName, p.path).CallWithContext(ctx, "org.freedesktop.portal.Session.Close", 0)
	}
	return p.c.Close() // closes signals
}
