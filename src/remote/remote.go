// Package remote moves the pointer and types on this computer, for another
// device. On Wayland, and where else it is there, that is done by the desktop's
// standard portal, which asks the user. On X11 it is an extension of the X
// server.
package remote

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// Event is something to do. Only one of Move, Scroll, Button, Text and Key is
// used.
type Event struct {
	Move   []float64 `json:"move,omitempty"`   // x and y, in points
	Scroll []float64 `json:"scroll,omitempty"` // the same, as with a touchpad
	Button string    `json:"button,omitempty"` // left, right or middle
	// Down and Up say what Button does. With neither it is a click.
	Down bool     `json:"down,omitempty"`
	Up   bool     `json:"up,omitempty"`
	Text string   `json:"text,omitempty"` // to type
	Key  string   `json:"key,omitempty"`  // one of keys, or a character
	Mods []string `json:"mods,omitempty"` // for Key: ctrl, alt, shift, super
}

const (
	mostMove = 5000
	mostText = 1000 // characters
)

// Device is what can be controlled.
type Device interface {
	Move(x, y float64) error
	Scroll(x, y float64) error
	Button(b Button, down bool) error
	// Key presses or releases the key for a keysym of X11.
	Key(sym uint32, down bool) error
	// Done is closed when the desktop has ended it.
	Done() <-chan struct{}
	Close() error
}

type Button int

const (
	Left Button = iota
	Middle
	Right
)

var buttons = map[string]Button{"left": Left, "middle": Middle, "right": Right}

var mods = map[string]uint32{"ctrl": 0xffe3, "alt": 0xffe9, "shift": 0xffe1, "super": 0xffeb}

var keys = map[string]uint32{
	"enter": 0xff0d, "backspace": 0xff08, "tab": 0xff09, "escape": 0xff1b, "delete": 0xffff, "insert": 0xff63, "super": 0xffeb,
	"home": 0xff50, "left": 0xff51, "up": 0xff52, "right": 0xff53, "down": 0xff54, "pageup": 0xff55, "pagedown": 0xff56, "end": 0xff57,
	"f1": 0xffbe, "f2": 0xffbf, "f3": 0xffc0, "f4": 0xffc1, "f5": 0xffc2, "f6": 0xffc3,
	"f7": 0xffc4, "f8": 0xffc5, "f9": 0xffc6, "f10": 0xffc7, "f11": 0xffc8, "f12": 0xffc9,
	"play": keyPlay, "next": keyNext, "previous": keyPrevious, "louder": keyLouder, "quieter": keyQuieter, "mute": keyMute,
}

const (
	keyQuieter  = 0x1008ff11
	keyMute     = 0x1008ff12
	keyLouder   = 0x1008ff13
	keyPlay     = 0x1008ff14
	keyPrevious = 0x1008ff16
	keyNext     = 0x1008ff17
)

func symOf(r rune) uint32 {
	switch {
	case r == '\n' || r == '\r':
		return keys["enter"]
	case r == '\t':
		return keys["tab"]
	case r >= 0x20 && r < 0x7f || r >= 0xa0 && r <= 0xff:
		return uint32(r)
	case r < 0x20 || r >= 0x7f && r < 0xa0:
		return 0
	}
	if s, ok := oldSyms[r]; ok {
		return s
	}
	return 0x01000000 | uint32(r)
}

// Hand carries out events, and remembers what is held down.
type Hand struct {
	Device
	held map[Button]bool
	// Pause is between pressing a key and letting go, as some desktops mix up
	// the order otherwise.
	Pause time.Duration
}

func NewHand(d Device) *Hand {
	return &Hand{Device: d, held: map[Button]bool{}, Pause: 4 * time.Millisecond}
}

// Do carries out one event. An event that makes no sense is an error, but not
// the end.
func (h *Hand) Do(e Event) error {
	switch {
	case e.Move != nil:
		x, y, err := two(e.Move)
		if err != nil {
			return err
		}
		return h.Move(x, y)
	case e.Scroll != nil:
		x, y, err := two(e.Scroll)
		if err != nil {
			return err
		}
		return h.Scroll(x, y)
	case e.Button != "":
		b, ok := buttons[e.Button]
		if !ok {
			return fmt.Errorf("no button %q", e.Button)
		}
		if !e.Up {
			h.held[b] = true
			if err := h.Button(b, true); err != nil {
				return err
			}
		}
		if e.Down {
			return nil
		}
		delete(h.held, b)
		return h.Button(b, false)
	case e.Text != "":
		if !utf8.ValidString(e.Text) || utf8.RuneCountInString(e.Text) > mostText {
			return errors.New("not usable as text")
		}
		for _, r := range e.Text {
			if s := symOf(r); s != 0 {
				if err := h.press(s, nil); err != nil {
					return err
				}
			}
		}
		return nil
	case e.Key != "":
		sym := keys[e.Key]
		if r, n := utf8.DecodeRuneInString(e.Key); sym == 0 && n == len(e.Key) && r != utf8.RuneError {
			// Upper case is for shift to make.
			sym = symOf([]rune(strings.ToLower(e.Key))[0])
		}
		if sym == 0 {
			return fmt.Errorf("no key %q", e.Key)
		}
		var with []uint32
		for _, m := range e.Mods {
			s, ok := mods[m]
			if !ok {
				return fmt.Errorf("no key %q", m)
			}
			with = append(with, s)
		}
		return h.press(sym, with)
	}
	return errors.New("nothing to do")
}

// press always lets go of what it has pressed.
func (h *Hand) press(sym uint32, with []uint32) (err error) {
	for _, m := range with {
		defer func() { err = errors.Join(err, h.Key(m, false)) }()
		if err := h.Key(m, true); err != nil {
			return err
		}
	}
	err = h.Key(sym, true)
	time.Sleep(h.Pause)
	err = errors.Join(err, h.Key(sym, false))
	time.Sleep(h.Pause)
	return err
}

// Close lets go of everything.
func (h *Hand) Close() error {
	for b := range h.held {
		h.Button(b, false)
	}
	return h.Device.Close()
}

func two(l []float64) (x, y float64, err error) {
	if len(l) != 2 {
		return 0, 0, errors.New("two numbers are needed")
	}
	for _, v := range l {
		if math.IsNaN(v) || math.Abs(v) > mostMove {
			return 0, 0, errors.New("too far")
		}
	}
	return l[0], l[1], nil
}

// ErrNone means that this desktop does not let programs do this.
var ErrNone = errors.New("this desktop has no way for programs to control it")

// Tokens keeps what the portal gives, so that it asks the user only once.
type Tokens interface {
	Load() string
	Save(string)
}

// Open gets ready to control this desktop. The user may be asked first.
func Open(ctx context.Context, t Tokens) (Device, error) {
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") != "" {
		if d, err := openX(); err == nil {
			return d, nil
		}
	}
	return openPortal(ctx, t)
}

// Possible tells whether there is a desktop at all.
func Possible() bool { return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != "" }
