package remote

import (
	"context"
	"errors"
	"os"

	"github.com/godbus/dbus/v5"
)

const castCall = "org.freedesktop.portal.ScreenCast."

// Cast is a screen that the desktop shows to this program: a node of PipeWire.
type Cast struct {
	*session
	Node uint32
	// Remote is the connection to PipeWire, which can only see that node.
	Remote *os.File
}

// OpenCast asks the desktop for a screen. The user chooses which one, and is not
// asked again if t still has what the desktop gave the last time.
func OpenCast(ctx context.Context, t Tokens) (_ *Cast, err error) {
	s, version, _, err := newSession(ctx, castCall, map[string]dbus.Variant{}, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	o := map[string]dbus.Variant{"types": dbus.MakeVariant(uint32(1)), "multiple": dbus.MakeVariant(false)} // a whole screen
	if v, err := s.o.GetProperty(castCall + "AvailableCursorModes"); err == nil {
		if m, _ := v.Value().(uint32); m&2 != 0 {
			o["cursor_mode"] = dbus.MakeVariant(uint32(2)) // the pointer is in the picture
		}
	}
	if version >= 4 {
		o["persist_mode"] = dbus.MakeVariant(uint32(2)) // until it is taken back
		if old := t.Load(); old != "" {
			o["restore_token"] = dbus.MakeVariant(old)
		}
	}
	if _, err := s.request(ctx, "SelectSources", []any{s.path}, o); err != nil {
		return nil, err
	}
	r, err := s.request(ctx, "Start", []any{s.path, ""}, map[string]dbus.Variant{})
	if err != nil {
		return nil, err
	}
	next, _ := r["restore_token"].Value().(string)
	t.Save(next) // each is good for one time
	var streams []struct {
		Node       uint32
		Properties map[string]dbus.Variant
	}
	if v, ok := r["streams"]; !ok || v.Store(&streams) != nil || len(streams) == 0 {
		return nil, errors.New("the desktop gave no screen")
	}
	var fd dbus.UnixFD
	if err := s.o.CallWithContext(ctx, castCall+"OpenPipeWireRemote", 0, s.path, map[string]dbus.Variant{}).Store(&fd); err != nil {
		return nil, err
	}
	return &Cast{s, streams[0].Node, os.NewFile(uintptr(fd), "pipewire")}, nil
}

func (c *Cast) Close() error {
	c.Remote.Close()
	return c.session.Close()
}
