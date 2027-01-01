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
	Mods []string `json:"mods,omitempty"` // for Key, Button and Scroll: ctrl, alt, shift, super

	// What follows is for sharing the mouse and keyboard of another computer.

	// Code is a key by its place on the keyboard, as the kernel counts them, so
	// that the layout of this computer counts. It needs Down or Up.
	Code uint16 `json:"code,omitempty"`
	// Text is, with Code, what the key types where it was pressed, for devices that
	// have no keyboard layout. Dead says that it types nothing by itself, such as an
	// accent. Again says that it is held and repeats, for those that do not do so.
	Dead  bool `json:"dead,omitempty"`
	Again bool `json:"again,omitempty"`
	// Place puts the pointer somewhere: 0, 0 is the upper left corner of the
	// screen, 1, 1 the lower right.
	Place []float64 `json:"place,omitempty"`
	// Release lets go of all keys and buttons, as the pointer is elsewhere now.
	Release bool `json:"release,omitempty"`
}

const (
	mostMove = 5000
	mostText = 1000 // characters
	mostCode = 247  // more do not fit on X11
)

// Device is what can be controlled.
type Device interface {
	Move(x, y float64) error
	Scroll(x, y float64) error
	Button(b Button, down bool) error
	// Key presses or releases the key for a keysym of X11.
	Key(sym uint32, down bool) error
	// Code does so for a key of the kernel's list.
	Code(code uint16, down bool) error
	Place(x, y float64) error
	Size() (w, h float64)
	// Done is closed when the desktop has ended it.
	Done() <-chan struct{}
	Close() error
}

// typer is a Device without a keyboard layout. It is told what a key types, which
// may be nothing.
type typer interface {
	Typed(code uint16, text string) error
}

// Layout is that of the keyboard of this computer.
type Layout interface {
	// Key tells what a key of the kernel's list types when it goes down. dead says
	// that it waits for the next one, such as an accent.
	Key(code uint16, down bool) (text string, dead bool)
	// Set is for desktops that tell which modifiers are held, and which of several
	// layouts counts. Otherwise Key counts them.
	Set(mods uint32, group int)
	// Group is for desktops that only tell which of several layouts counts, from 0.
	Group(n int)
	// Reset forgets what is held.
	Reset()
	Close()
}

// NewLayout, if set, makes one from the text of a keymap, or else from its names
// in the way of X11: rules, model, layout, variant and options. See package xkb.
var NewLayout func(text string, names []string) (Layout, error)

// Modifier says whether a key of the kernel's list only changes others.
func Modifier(code uint16) bool { return codeMods[code] != 0 || code == 58 || code == 69 }

type Button int

const (
	Left Button = iota
	Middle
	Right
	Back
	Forward
)

var buttons = map[string]Button{"left": Left, "middle": Middle, "right": Right, "back": Back, "forward": Forward}

// buttonCodes are those of the kernel.
var buttonCodes = map[Button]int32{Left: 0x110, Right: 0x111, Middle: 0x112, Back: 0x113, Forward: 0x114}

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
	keys map[uint16]bool
	with map[uint32]bool // keys that are held as long as a button is
	// Pause is between pressing a key and letting go, as some desktops mix up
	// the order otherwise.
	Pause time.Duration
}

func NewHand(d Device) *Hand {
	return &Hand{Device: d, held: map[Button]bool{}, keys: map[uint16]bool{}, with: map[uint32]bool{}, Pause: 4 * time.Millisecond}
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
		with, err := modsOf(e.Mods)
		if err != nil {
			return err
		}
		return h.holding(with, func() error { return h.Scroll(x, y) })
	case e.Place != nil:
		x, y, err := two(e.Place)
		if err != nil {
			return err
		}
		w, y1 := h.Size()
		return h.Place(math.Round(min(1, max(0, x))*(w-1)), math.Round(min(1, max(0, y))*(y1-1)))
	case e.Release:
		return h.release()
	case e.Code != 0:
		if e.Code > mostCode || e.Down == e.Up {
			return errors.New("no such key")
		}
		typer, ok := h.Device.(typer)
		if e.Down == h.keys[e.Code] && !(ok && e.Down && e.Again) {
			return nil // it repeats by itself
		}
		if e.Down {
			h.keys[e.Code] = true
		} else {
			delete(h.keys, e.Code)
		}
		if ok && e.Down && (e.Text != "" || e.Dead) {
			if !utf8.ValidString(e.Text) || utf8.RuneCountInString(e.Text) > 10 {
				return errors.New("not usable as text")
			}
			return typer.Typed(e.Code, e.Text)
		}
		return h.Code(e.Code, e.Down)
	case e.Button != "":
		b, ok := buttons[e.Button]
		if !ok {
			return fmt.Errorf("no button %q", e.Button)
		}
		with, err := modsOf(e.Mods)
		if err != nil {
			return err
		}
		if !e.Up {
			h.held[b] = true
			for _, m := range with { // until a button is let go, for dragging
				if h.with[m] {
					continue
				}
				h.with[m] = true
				if err := h.Key(m, true); err != nil {
					return err
				}
			}
			if err := h.Button(b, true); err != nil {
				return err
			}
		}
		if e.Down {
			return nil
		}
		delete(h.held, b)
		return errors.Join(h.Button(b, false), h.without())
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
		with, err := modsOf(e.Mods)
		if err != nil {
			return err
		}
		return h.press(sym, with)
	}
	return errors.New("nothing to do")
}

func modsOf(names []string) (l []uint32, err error) {
	for _, m := range names {
		s, ok := mods[m]
		if !ok {
			return nil, fmt.Errorf("no key %q", m)
		}
		l = append(l, s)
	}
	return l, nil
}

// holding does something with keys held, and always lets go of them.
func (h *Hand) holding(with []uint32, do func() error) (err error) {
	for _, m := range with {
		defer func() { err = errors.Join(err, h.Key(m, false)) }()
		if err := h.Key(m, true); err != nil {
			return err
		}
	}
	return do()
}

// without lets go of the keys that were held for a button.
func (h *Hand) without() (err error) {
	for m := range h.with {
		err = errors.Join(err, h.Key(m, false))
	}
	clear(h.with)
	return err
}

func (h *Hand) press(sym uint32, with []uint32) error {
	return h.holding(with, func() error {
		err := h.Key(sym, true)
		time.Sleep(h.Pause)
		err = errors.Join(err, h.Key(sym, false))
		time.Sleep(h.Pause)
		return err
	})
}

// Close lets go of everything.
func (h *Hand) Close() error {
	h.release()
	return h.Device.Close()
}

func (h *Hand) release() (err error) {
	for b := range h.held {
		err = errors.Join(err, h.Button(b, false))
	}
	for k := range h.keys {
		err = errors.Join(err, h.Code(k, false))
	}
	clear(h.held)
	clear(h.keys)
	return errors.Join(err, h.without())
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

// Open gets ready to control this desktop. The user may be asked first. Screens
// tells where they are, for desktops that do not.
func Open(ctx context.Context, t Tokens, screens func() []Screen) (Device, error) {
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") != "" {
		if d, err := openX(); err == nil {
			return d, nil
		}
	}
	return openPortal(ctx, t, screens)
}

// Possible tells whether there is a desktop at all.
func Possible() bool { return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != "" }
