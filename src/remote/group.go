package remote

import (
	"context"

	"github.com/godbus/dbus/v5"
)

const (
	kdeKeyboard = "org.kde.keyboard"
	kdeLayouts  = "org.kde.KeyboardLayouts"
)

// watchGroup tells which of several keyboard layouts is in use, and when that
// changes, until ctx ends. Only KDE can tell, and only it needs to: the others say
// it with the keys.
func watchGroup(ctx context.Context, is func(int)) {
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	defer c.Close()
	news := make(chan *dbus.Signal, 20)
	c.Signal(news)
	if c.AddMatchSignal(dbus.WithMatchObjectPath("/Layouts"), dbus.WithMatchInterface(kdeLayouts), dbus.WithMatchMember("layoutChanged")) != nil {
		return
	}
	var n uint32
	if c.Object(kdeKeyboard, "/Layouts").CallWithContext(ctx, kdeLayouts+".getLayout", dbus.FlagNoAutoStart).Store(&n) != nil {
		return
	}
	is(int(n))
	for {
		select {
		case <-ctx.Done():
			return
		case s, ok := <-news:
			if !ok {
				return
			}
			if len(s.Body) == 1 {
				if n, ok := s.Body[0].(uint32); ok {
					is(int(n))
				}
			}
		}
	}
}
