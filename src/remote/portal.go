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

	keyboard, pointer = 1, 2 // kinds of device
)

// Media keys go as codes of the kernel, as they are not in every layout.
var codes = map[uint32]int32{keyQuieter: 114, keyMute: 113, keyLouder: 115, keyPlay: 164, keyPrevious: 165, keyNext: 163}

type portal struct {
	c       *dbus.Conn
	o       dbus.BusObject
	session dbus.ObjectPath
	signals chan *dbus.Signal
	done    chan struct{}
	once    sync.Once
}

// ErrRefused means that the user said no.
var ErrRefused = errors.New("it was not allowed on that computer")

func openPortal(ctx context.Context, t Tokens) (_ Device, err error) {
	if !vault.HasSession() {
		return nil, ErrNone
	}
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, ErrNone
	}
	p := &portal{c: c, o: c.Object(portalName, portalPath), signals: make(chan *dbus.Signal, 20), done: make(chan struct{})}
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
	v, err := p.o.GetProperty(desktopCall + "version")
	version, ok := v.Value().(uint32)
	if err != nil || !ok {
		return nil, ErrNone
	}
	for _, m := range [][]dbus.MatchOption{
		{dbus.WithMatchInterface("org.freedesktop.portal.Request"), dbus.WithMatchMember("Response")},
		{dbus.WithMatchInterface("org.freedesktop.portal.Session"), dbus.WithMatchMember("Closed")},
	} {
		if err := c.AddMatchSignalContext(ctx, append(m, dbus.WithMatchSender(portalName))...); err != nil {
			return nil, err
		}
	}
	c.Signal(p.signals)

	r, err := p.request(ctx, "CreateSession", nil, map[string]dbus.Variant{"session_handle_token": dbus.MakeVariant(token())})
	if err != nil {
		return nil, err
	}
	s, _ := r["session_handle"].Value().(string) // a string, for historical reasons
	if p.session = dbus.ObjectPath(s); !p.session.IsValid() {
		return nil, errors.New("the desktop gave no session")
	}
	o := map[string]dbus.Variant{"types": dbus.MakeVariant(uint32(keyboard | pointer))}
	if version >= 2 {
		o["persist_mode"] = dbus.MakeVariant(uint32(2)) // until it is taken back
		if old := t.Load(); old != "" {
			o["restore_token"] = dbus.MakeVariant(old)
		}
	}
	if _, err := p.request(ctx, "SelectDevices", []any{p.session}, o); err != nil {
		return nil, err
	}
	if r, err = p.request(ctx, "Start", []any{p.session, ""}, map[string]dbus.Variant{}); err != nil {
		return nil, err
	}
	next, _ := r["restore_token"].Value().(string)
	t.Save(next) // each is good for one time
	if got, _ := r["devices"].Value().(uint32); got&(keyboard|pointer) == 0 {
		return nil, ErrRefused
	}
	go p.watch()
	return p, nil
}

func token() string { return "personalsync" + strings.ToLower(rand.Text()) }

// request calls a method that answers later, with a signal.
func (p *portal) request(ctx context.Context, method string, args []any, options map[string]dbus.Variant) (map[string]dbus.Variant, error) {
	options["handle_token"] = dbus.MakeVariant(token())
	var handle dbus.ObjectPath
	if err := p.o.CallWithContext(ctx, desktopCall+method, 0, append(args, options)...).Store(&handle); err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	for {
		select {
		case <-ctx.Done():
			p.c.Object(portalName, handle).Call("org.freedesktop.portal.Request.Close", 0) // takes the question away
			return nil, ctx.Err()
		case s := <-p.signals:
			if s == nil {
				return nil, errors.New("the desktop has ended")
			}
			if s.Path != handle || s.Name != "org.freedesktop.portal.Request.Response" {
				continue
			}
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
}

func (p *portal) watch() {
	for s := range p.signals {
		if s.Path == p.session && s.Name == "org.freedesktop.portal.Session.Closed" {
			break
		}
	}
	p.once.Do(func() { close(p.done) })
}

func (p *portal) call(method string, args ...any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args = append([]any{p.session, map[string]dbus.Variant{}}, args...)
	return p.o.CallWithContext(ctx, desktopCall+method, 0, args...).Err
}

func state(down bool) uint32 {
	if down {
		return 1
	}
	return 0
}

func (p *portal) Move(x, y float64) error   { return p.call("NotifyPointerMotion", x, y) }
func (p *portal) Scroll(x, y float64) error { return p.call("NotifyPointerAxis", x, y) }

func (p *portal) Button(b Button, down bool) error {
	return p.call("NotifyPointerButton", map[Button]int32{Left: 0x110, Right: 0x111, Middle: 0x112}[b], state(down))
}

func (p *portal) Key(sym uint32, down bool) error {
	if c := codes[sym]; c != 0 {
		return p.call("NotifyKeyboardKeycode", c, state(down))
	}
	return p.call("NotifyKeyboardKeysym", int32(sym), state(down))
}

func (p *portal) Done() <-chan struct{} { return p.done }

func (p *portal) Close() error {
	if p.session != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		p.c.Object(portalName, p.session).CallWithContext(ctx, "org.freedesktop.portal.Session.Close", 0)
	}
	return p.c.Close() // closes signals
}
