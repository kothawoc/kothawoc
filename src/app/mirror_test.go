package app

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestMirror(t *testing.T) {
	a, b := linked(t) // a is a computer, b a phone
	done := make(chan string, 9)
	p := b.Profile
	ok(t, b.Stop())
	b.mirrorer = func(action, key, text string) error { done <- action + " " + key + " " + text; return nil }
	b.ring = func(yes bool, by string) error { done <- fmt.Sprint("ring ", yes, " ", by); return nil }
	level := make(chan *Battery, 9)
	level <- &Battery{Percent: 12}
	b.battery = func() *Battery { return <-level }
	b.start(p)
	until(t, "gone", func() bool { return len(a.node.Links()) == 0 })
	relink(a, b)
	d := func() Device { return a.state().Devices[0] }

	until(t, "battery", func() bool { x := d().Battery; return x != nil && x.Percent == 12 })
	if n := <-a.notes; n.Title != "Battery is low" || n.Text != "12 % left." {
		t.Errorf("%+v", n)
	}
	if err := a.receiveStatus(b.Profile.ID, status{Battery: &Battery{Percent: 101}}); err == nil {
		t.Error("too full")
	}
	ok(t, a.receiveStatus(b.Profile.ID, status{Battery: &Battery{Percent: 12, Charging: true}}))
	if n := <-a.notes; !n.Gone {
		t.Errorf("%+v", n)
	}
	ok(t, a.Find(b.id(), false))
	ok(t, a.Find(b.id(), true))
	if x, y := <-done, <-done; x != "ring true a" || y != "ring false a" {
		t.Error(x, y)
	}
	if err := b.Find(a.id(), false); err == nil {
		t.Error("rings without a bell")
	}

	now := time.Now().UnixMilli()
	mum := AppNote{Key: "0|chat|1", App: "Chat", Title: "Mum", Text: "Tea?\x1b", Time: now, CanReply: true, Buttons: [3]string{"Mark as read", "Mute\n"}}
	old := AppNote{Key: "0|mail|2", App: "Mail", Title: "Old", Time: now - 3600e3}
	b.mirrorNow([]AppNote{old, mum})
	time.Sleep(50 * time.Millisecond)
	if d().Mirrors || len(a.notes) > 0 || a.mirrorDo(b.id(), mum.Key, "dismiss", "") == nil {
		t.Error("without leave")
	}
	ok(t, b.allowMirror(a.id(), true))
	until(t, "both", func() bool { return len(d().Notes) == 2 && d().Notes[0].Title == "Mum" })
	n := <-a.notes // only the new one
	if n.From != "Chat (b)" || n.Title != "Mum" || n.Text != "Tea?" || len(a.notes) > 0 {
		t.Errorf("%+v", n)
	}
	n.Act("dismiss")
	if s := <-done; s != "dismiss 0|chat|1 " {
		t.Error(s)
	}
	ok(t, n.Reply("Yes"))
	if s := <-done; s != "reply 0|chat|1 Yes" {
		t.Error(s)
	}
	if len(n.Buttons) != 3 || n.Buttons[1].Label != "Mark as read" || n.Buttons[2].Label != "Mute" {
		t.Error(n.Buttons)
	}
	n.Act(n.Buttons[2].Key)
	if s := <-done; s != "press 0|chat|1 Mute" {
		t.Error(s)
	}
	if a.mirrorDo(b.id(), mum.Key, "press", "Delete") == nil || a.mirrorDo(b.id(), old.Key, "press", "") == nil {
		t.Error("pressed what is not there")
	}
	ok(t, b.hideApp("mail", true))
	until(t, "hidden", func() bool { return len(d().Notes) == 1 })
	if n := <-a.notes; !n.Gone {
		t.Errorf("%+v", n)
	}
	ok(t, b.hideApp("mail", false))
	until(t, "shown again", func() bool { return len(d().Notes) == 2 })
	if b.hideApp("none", true) == nil || b.state().Apps["chat"].Name != "Chat" {
		t.Error(b.state().Apps)
	}
	mum.Text = "Now!"
	b.mirrorNow([]AppNote{mum})
	if n := <-a.notes; !n.Gone || !strings.HasSuffix(n.ID, old.Key) {
		t.Errorf("%+v", n)
	}
	if n := <-a.notes; n.Text != "Now!" {
		t.Errorf("%+v", n)
	}
	b.mirrorNow([]AppNote{mum}) // nothing new
	for _, l := range a.node.Links() {
		l.Close()
	}
	if n := <-a.notes; !n.Gone {
		t.Errorf("%+v", n)
	}
	until(t, "forgotten", func() bool { return !d().Mirrors && d().Battery == nil })
	relink(a, b)
	until(t, "again", func() bool { return len(d().Notes) == 1 })
	<-a.notes
	ok(t, b.allowMirror(a.id(), false))
	until(t, "taken back", func() bool { return !d().Mirrors })
	close(level) // so that it can stop
}

// A battery stays low over many short connections. That is told once.
func TestLowBatteryOnce(t *testing.T) {
	a, b := newDev(t, "a"), newDev(t, "b")
	from := b.Profile.ID
	low := status{Battery: &Battery{Percent: 9}}
	ok(t, a.receiveStatus(from, low))
	if n := <-a.notes; n.Title != "Battery is low" {
		t.Error(n)
	}
	a.gone(from)
	ok(t, a.receiveStatus(from, status{Ring: true})) // it does not know yet
	ok(t, a.receiveStatus(from, low))
	if len(a.notes) != 0 {
		t.Error("told again", <-a.notes)
	}
	a.gone(from)
	ok(t, a.receiveStatus(from, status{Battery: &Battery{Percent: 90}}))
	if n := <-a.notes; !n.Gone {
		t.Error(n)
	}
}

// A phone that has just been restarted may not know its battery.
func TestBatteryUnknown(t *testing.T) {
	a, b := newDev(t, "a"), newDev(t, "b")
	ok(t, a.receiveStatus(b.Profile.ID, status{Battery: &Battery{Percent: 9}}))
	ok(t, a.receiveStatus(b.Profile.ID, status{Ring: true}))
}
