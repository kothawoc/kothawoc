// Package clipboard uses the desktop's clipboard without a window in front, which
// programs usually need for that on Wayland.
//
// On KDE this goes through its clipboard manager, Klipper, on GNOME as a program for
// X11, and on other Wayland desktops through what they have for such managers. What
// password managers mark as secret is left out.
package clipboard

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/godbus/dbus/v5"

	"kothawoc/vault"
)

// ErrNone means that there is no such manager.
var ErrNone = errors.New("no clipboard manager that can be used")

const (
	name   = "org.kde.klipper"
	object = "/klipper"
	iface  = "org.kde.klipper.klipper"
	signal = "clipboardHistoryUpdated"
)

func with(f func(context.Context, dbus.BusObject) error) error {
	if !vault.HasSession() {
		return ErrNone
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The desktop may have come since the last time, or be another one.
	c, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return ErrNone
	}
	defer c.Close()
	var there bool
	if err := c.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, name).Store(&there); err != nil || !there {
		return ErrNone
	}
	return f(ctx, c.Object(name, object))
}

// Set puts text on the clipboard.
func Set(text string) error {
	err := with(func(ctx context.Context, o dbus.BusObject) error {
		return o.CallWithContext(ctx, iface+".setClipboardContents", 0, text).Err
	})
	if !errors.Is(err, ErrNone) {
		return err
	}
	w, err := current()
	if err != nil {
		return err
	}
	return w.set(text, textMimes)
}

// Get returns the text on the clipboard, or "".
func Get() (text string, err error) {
	err = with(func(ctx context.Context, o dbus.BusObject) error {
		return o.CallWithContext(ctx, iface+".getClipboardContents", 0).Store(&text)
	})
	if !errors.Is(err, ErrNone) {
		return text, err
	}
	w, err := current()
	if err != nil {
		return "", err
	}
	return w.get(textMimes, nil, mostText)
}

// Watch calls changed when something was copied, until ctx ends. It also works
// if the manager starts later. Without a desktop it returns at once.
func Watch(ctx context.Context, changed func()) {
	if !vault.HasSession() && os.Getenv("WAYLAND_DISPLAY") == "" {
		return
	}
	for ctx.Err() == nil {
		if errors.Is(with(func(context.Context, dbus.BusObject) error { return nil }), ErrNone) {
			watchDesktop(ctx, changed)
		}
		watch(ctx, changed)
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Second): // the bus went away
		}
	}
}

func watch(ctx context.Context, changed func()) {
	c, err := dbus.ConnectSessionBus(dbus.WithContext(ctx)) // also closes it
	if err != nil {
		return
	}
	defer c.Close()
	if c.AddMatchSignal(dbus.WithMatchSender(name), dbus.WithMatchInterface(iface), dbus.WithMatchMember(signal)) != nil {
		return
	}
	got := make(chan *dbus.Signal, 10)
	c.Signal(got)
	for {
		select {
		case <-ctx.Done():
			return
		case s := <-got:
			if s == nil {
				return
			}
			if s.Name == iface+"."+signal {
				changed()
			}
		}
	}
}
