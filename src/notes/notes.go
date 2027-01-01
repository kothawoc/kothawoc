// Package notes shows notifications on the desktop, in the way that is standard on
// Linux.
package notes

import (
	"bytes"
	"cmp"
	"context"
	"html"
	"image/color"
	"image/jpeg"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"personalsync/app"
	"personalsync/vault"
)

const (
	busName = "org.freedesktop.Notifications"
	busPath = "/org/freedesktop/Notifications"
)

type desktop struct {
	mu    sync.Mutex
	shown map[string]uint32   // by Note.ID
	acts  map[uint32]app.Note // those with buttons or an answer
	live  *dbus.Conn          // hears about the buttons
}

// Show returns what shows a note, if somebody uses a desktop. It returns nil
// where that can never be.
func Show() func(app.Note) error {
	if !vault.HasSession() {
		return nil
	}
	d := &desktop{shown: map[string]uint32{}, acts: map[uint32]app.Note{}}
	return d.show
}

func (d *desktop) show(n app.Note) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	old := d.shown[n.ID]
	if n.Gone && old == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The desktop may have come since the last time, or be another one.
	c, active := d.live, n.Act != nil || n.Reply != nil
	if c == nil {
		var err error
		if c, err = dbus.ConnectSessionBus(); err != nil {
			return err
		}
		if !active {
			defer c.Close()
		} else if err := d.listen(ctx, c); err != nil {
			c.Close()
			return err
		}
	}
	o := c.Object(busName, busPath)
	const method = busName + "."
	if n.Gone {
		delete(d.shown, n.ID)
		delete(d.acts, old)
		return o.CallWithContext(ctx, method+"CloseNotification", 0, old).Err
	}
	var can []string
	if err := o.CallWithContext(ctx, method+"GetCapabilities", 0).Store(&can); err != nil {
		return err
	}
	text := n.Text
	if slices.Contains(can, "body-markup") {
		text = html.EscapeString(text)
	}
	buttons := []string{}
	if n.Act != nil && slices.Contains(can, "actions") {
		for _, b := range n.Buttons {
			buttons = append(buttons, b.Key, b.Label)
		}
	}
	if n.Reply != nil && slices.Contains(can, "inline-reply") {
		buttons = append(buttons, "inline-reply", cmp.Or(n.ReplyLabel, "Reply"))
	}
	hints, stay := map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant("personalsync")}, int32(-1)
	if n.Urgent {
		hints["urgency"] = dbus.MakeVariant(byte(2))
		stay = 0 // until it is taken away
	}
	if p := pixels(n.Picture); p != nil {
		hints["image-data"] = dbus.MakeVariant(*p)
	}
	var id uint32
	err := o.CallWithContext(ctx, method+"Notify", 0, cmp.Or(n.From, "PersonalSync"), old, "personalsync", n.Title, text, buttons, hints, stay).Store(&id)
	if err != nil {
		return err
	}
	delete(d.acts, old)
	if n.ID != "" {
		d.shown[n.ID] = id
	}
	if active {
		d.acts[id] = n
	}
	return nil
}

// raw is a picture as the standard wants it.
type raw struct {
	W, H, Stride   int32
	Alpha          bool
	Bits, Channels int32
	Data           []byte
}

func pixels(b []byte) *raw {
	p, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	r := p.Bounds()
	out := &raw{int32(r.Dx()), int32(r.Dy()), int32(3 * r.Dx()), false, 8, 3, make([]byte, 0, 3*r.Dx()*r.Dy())}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := color.RGBAModel.Convert(p.At(x, y)).(color.RGBA)
			out.Data = append(out.Data, c.R, c.G, c.B)
		}
	}
	return out
}

// listen keeps the connection, as the desktop tells only the one that has shown
// a note when a button is pressed.
func (d *desktop) listen(ctx context.Context, c *dbus.Conn) error {
	if err := c.AddMatchSignalContext(ctx, dbus.WithMatchSender(busName), dbus.WithMatchInterface(busName)); err != nil {
		return err
	}
	signals := make(chan *dbus.Signal, 20)
	c.Signal(signals)
	d.live = c
	go func() {
		for s := range signals {
			var id uint32
			if len(s.Body) > 0 {
				id, _ = s.Body[0].(uint32)
			}
			d.mu.Lock()
			n, ok := d.acts[id]
			d.mu.Unlock()
			if !ok || len(s.Body) < 2 {
				continue
			}
			switch strings.TrimPrefix(s.Name, busName+".") {
			case "ActionInvoked":
				if key, ok := s.Body[1].(string); ok && n.Act != nil {
					go n.Act(key)
				}
			case "NotificationReplied": // as KDE and others have it
				if text, ok := s.Body[1].(string); ok && n.Reply != nil && strings.TrimSpace(text) != "" {
					go n.Reply(text)
				}
			case "NotificationClosed":
				d.mu.Lock()
				delete(d.acts, id)
				d.mu.Unlock()
			}
		}
		d.mu.Lock()
		if d.live == c {
			d.live = nil
		}
		d.mu.Unlock()
	}()
	return nil
}
