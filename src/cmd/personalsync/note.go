package main

import (
	"cmp"
	"context"
	"html"
	"slices"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"personalsync/app"
	"personalsync/vault"
)

// desktopNotes shows notifications on the desktop, if somebody uses one while
// this runs without a window. It returns nil where that can never be.
func desktopNotes() func(app.Note) error {
	if !vault.HasSession() {
		return nil
	}
	var mu sync.Mutex
	shown := map[string]uint32{} // by Note.ID
	return func(n app.Note) error {
		mu.Lock()
		defer mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// The desktop may have come since the last time, or be another one.
		c, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
		if err != nil {
			return err
		}
		defer c.Close()
		o := c.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
		const method = "org.freedesktop.Notifications."
		var can []string
		if err := o.CallWithContext(ctx, method+"GetCapabilities", 0).Store(&can); err != nil {
			return err
		}
		text := n.Text
		if slices.Contains(can, "body-markup") {
			text = html.EscapeString(text)
		}
		var id uint32
		err = o.CallWithContext(ctx, method+"Notify", 0, cmp.Or(n.From, "PersonalSync"), shown[n.ID], "personalsync",
			n.Title, text, []string{}, map[string]dbus.Variant{}, int32(-1)).Store(&id)
		if err == nil && n.ID != "" {
			shown[n.ID] = id
		}
		return err
	}
}
