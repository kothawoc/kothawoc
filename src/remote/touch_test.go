package remote

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestTouch(t *testing.T) {
	var did []string
	var bad error
	d := NewTouch(func(x Touch) error {
		s := x.Do
		switch x.Do {
		case "key":
			s += fmt.Sprintf(" %s%s %x", x.Key, x.Text, x.Mods)
			if x.Code {
				s += " code"
			}
		case "press", "release":
			s += fmt.Sprint(" ", x.Button)
		case "end":
		default:
			s += fmt.Sprint(" ", x.X, " ", x.Y)
		}
		did = append(did, s)
		return bad
	}, func() (w, h float64, err error) { return 401, 801, nil })
	h := NewHand(d)
	h.Pause = 0
	for _, c := range []struct {
		e    Event
		want string
	}{
		{Event{Move: []float64{3, -4}}, "move 3 -4"},
		{Event{Place: []float64{.5, 1}}, "place 200 800"},
		{Event{Button: "left"}, "press 0, release 0"},
		{Event{Button: "right"}, "press 2, release 2"},
		{Event{Text: "A\u20ac\u65e5\n"}, "key A 0, key \u20ac 0, key \u65e5 0, key ENTER 0"},
		{Event{Key: "c", Mods: []string{"ctrl"}}, "key c 3000"},
		{Event{Key: "tab", Mods: []string{"shift"}}, "key TAB 41"},
		{Event{Key: "super"}, "key super 0"},
		{Event{Key: "a", Mods: []string{"super"}}, "key a 30000"},
		{Event{Key: "escape"}, "key escape 0"},
		{Event{Key: "louder"}, "key louder 0"},
		{Event{Code: 42, Down: true}, ""},
		{Event{Code: 30, Down: true}, "key A 41 code"},
		{Event{Code: 30, Up: true}, ""},
		{Event{Release: true}, ""},
		{Event{Code: 11, Down: true}, "key 0 0 code"},
		{Event{Code: 58, Down: true}, ""},
		{Event{Code: 50, Down: true}, "key M 100000 code"},
		{Event{Code: 125, Down: true}, ""},
		{Event{Code: 125, Up: true}, "key super 100000"},
		{Event{Code: 240, Down: true}, ""},
		{Event{Code: 58, Up: true}, ""},
		{Event{Code: 58, Down: true}, ""},
		{Event{Code: 100, Down: true}, ""},
		{Event{Code: 5, Down: true, Text: "\u20ac"}, "key \u20ac 0"},
		{Event{Code: 5, Down: true}, ""}, // repeats by itself
		{Event{Code: 5, Down: true, Again: true, Text: "\u20ac"}, "key \u20ac 0"},
		{Event{Code: 15, Down: true}, "key TAB 12 code"},
		{Event{Code: 100, Up: true}, ""},
		{Event{Code: 40, Down: true, Dead: true}, ""},
		{Event{Code: 29, Down: true}, ""},
		{Event{Code: 46, Down: true, Text: "\u0441"}, "key C 3000 code"},
		{Event{Scroll: []float64{0, -15}}, "zoom 0 -15"},
		{Event{Code: 29, Up: true}, ""},
		{Event{Scroll: []float64{0, -15}}, "scroll 0 -15"},
		{Event{Scroll: []float64{0, 15}, Mods: []string{"ctrl"}}, "zoom 0 15"},
		{Event{Scroll: []float64{0, 15}}, "scroll 0 15"},
	} {
		did = nil
		if err := h.Do(c.e); err != nil {
			t.Error(err)
		}
		if got := strings.Join(did, ", "); got != c.want {
			t.Errorf("%+v did %q, not %q", c.e, got, c.want)
		}
	}
	select {
	case <-d.Done():
		t.Error("ended")
	default:
	}
	bad = errors.New("switched off")
	h.Do(Event{Move: []float64{1, 1}})
	<-d.Done()
}
