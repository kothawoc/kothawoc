package app

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"personalsync/screen"
)

type shownCamera struct {
	*seen
	closed *atomic.Int32
}

func (c shownCamera) Show(p screen.Picture) { c.show(p) }
func (c shownCamera) Close()                { c.closed.Add(1) }

func TestCamera(t *testing.T) {
	phone, desk := linked(t)
	var opened, off, closed atomic.Int32
	restart := func(d *dev, more func(*Options)) {
		t.Helper()
		p := d.Profile
		ok(t, d.Stop())
		d.more = more
		d.start(p)
		relink(phone, desk)
		until(t, "linked", func() bool { return len(phone.node.Links()) > 0 && len(desk.node.Links()) > 0 })
	}
	restart(phone, func(o *Options) {
		o.Camera = func(context.Context) (screen.Source, error) {
			opened.Add(1)
			return &countedWall{wall{done: make(chan struct{})}, &off}, nil
		}
		o.Compress = func() screen.Encoder { return plain{} }
	})
	give := Request{Do: "camera", Action: "give", ID: desk.id()}

	// Where there is no use for it, the camera stays off.
	if _, err := phone.Call(give); err == nil || !strings.Contains(err.Error(), "cannot offer") || opened.Load() != 0 {
		t.Error(err, opened.Load())
	}
	s := &seen{}
	name := DeviceName(desk.Profile, phone.Profile.ID)
	restart(desk, func(o *Options) {
		o.Expand = func() (screen.Decoder, error) { return plain{}, nil }
		o.ShowCamera = func(n string) (CameraOut, error) {
			if n != name {
				t.Error(n)
			}
			return shownCamera{s, &closed}, nil
		}
	})
	comes := func() {
		t.Helper()
		n := s.count()
		until(t, "pictures", func() bool { return s.count() > n+3 })
	}
	over := func() {
		t.Helper()
		until(t, "off on both", func() bool {
			return phone.state().Filming == "" && !desk.state().Devices[0].IsCamera && off.Load() == opened.Load()
		})
		n := s.count()
		time.Sleep(200 * time.Millisecond)
		if s.count() != n {
			t.Error("still comes")
		}
	}
	phone.call(give)
	comes()
	if phone.state().Filming != desk.id() || !desk.state().Devices[0].IsCamera {
		t.Error("not shown")
	}
	// It goes on after a lost link.
	for _, l := range phone.node.Links() {
		l.Close()
	}
	until(t, "lost", func() bool { return closed.Load() > 0 })
	relink(phone, desk)
	comes()
	if opened.Load() != 1 {
		t.Error("the camera was switched off and on")
	}
	phone.call(Request{Do: "camera", Action: "stop"})
	over()

	// And is ended from the other side.
	phone.call(give)
	comes()
	desk.call(Request{Do: "camera", Action: "stop", ID: phone.id()})
	over()
	phone.call(give) // again
	comes()
	phone.call(give) // twice
	comes()
	phone.call(Request{Do: "camera", Action: "stop"})
	over()

	// A device that is removed does not keep it until it would have come back.
	phone.call(give)
	comes()
	phone.call(Request{Do: "device.remove", ID: desk.id()})
	until(t, "off", func() bool { return phone.state().Filming == "" && off.Load() == opened.Load() })
	// And a stranger gets nothing.
	n := opened.Load()
	stranger := newDev(t, "c")
	if phone.giveCamera(stranger.id()) == nil || opened.Load() != n {
		t.Error("given to a stranger")
	}
}
