package remote

import (
	"errors"
	"math"
	"sync"
)

// Touch is something for a phone to do. It has no pointer or keyboard of its
// own, so a service there makes gestures and types.
type Touch struct {
	// Do is "move", "place", "scroll" or "zoom", with X and Y; "press" or "release", with
	// Button; "key", with either Key or Text, and Mods; or "end".
	Do     string
	X, Y   float64
	Button Button
	Key    string // as Android names it, or one of keys
	Text   string // one character
	Mods   int    // as Android counts them
	// Code says that Key is a place on the keyboard, which may have a character.
	Code bool
}

const (
	modShift = 0x1 | 0x40
	modAlt   = 0x2 | 0x10
	modCtrl  = 0x1000 | 0x2000
	modSuper = 0x10000 | 0x20000
	modCaps  = 0x100000
)

type touch struct {
	do   func(Touch) error
	size func() (w, h float64, err error)

	mu    sync.Mutex
	mods  int
	altGr bool
	alone bool // super was pressed, and nothing else since
	done  chan struct{}
	once  sync.Once
}

// NewTouch is the device for what do carries out. The first error ends it.
func NewTouch(do func(Touch) error, size func() (w, h float64, err error)) Device {
	return &touch{do: do, size: size, done: make(chan struct{})}
}

func (t *touch) send(x Touch) error {
	err := t.do(x)
	if err != nil {
		t.once.Do(func() { close(t.done) })
	}
	return err
}

func (t *touch) Move(x, y float64) error  { return t.send(Touch{Do: "move", X: x, Y: y}) }
func (t *touch) Place(x, y float64) error { return t.send(Touch{Do: "place", X: x, Y: y}) }

// Scroll with Ctrl zooms, as on a computer.
func (t *touch) Scroll(x, y float64) error {
	t.mu.Lock()
	ctrl := t.mods&modCtrl != 0
	t.mu.Unlock()
	if ctrl {
		return t.send(Touch{Do: "zoom", X: x, Y: y})
	}
	return t.send(Touch{Do: "scroll", X: x, Y: y})
}

func (t *touch) Button(b Button, down bool) error {
	if down {
		return t.send(Touch{Do: "press", Button: b})
	}
	return t.send(Touch{Do: "release", Button: b})
}

func (t *touch) Size() (w, h float64) {
	w, h, err := t.size()
	if err != nil || w < 1 || h < 1 || math.IsNaN(w+h) {
		return 400, 800
	}
	return w, h
}

func (t *touch) Done() <-chan struct{} { return t.done }

func (t *touch) Close() error {
	if err := t.do(Touch{Do: "end"}); err != nil {
		return errors.New("the phone has ended it")
	}
	return nil
}

var symMods = map[uint32]int{
	0xffe1: modShift, 0xffe2: modShift, 0xffe3: modCtrl, 0xffe4: modCtrl, 0xffe9: modAlt, 0xffea: modAlt, 0xffeb: modSuper, 0xffec: modSuper,
}

// touchKeys has the names of Android, or in small letters what its service does
// in another way than with a key.
var touchKeys = map[uint32]string{
	0xff0d: "ENTER", 0xff08: "DEL", 0xff09: "TAB", 0xff1b: "escape", 0xffff: "FORWARD_DEL", 0xff63: "INSERT",
	0xff50: "MOVE_HOME", 0xff57: "MOVE_END", 0xff51: "DPAD_LEFT", 0xff52: "DPAD_UP", 0xff53: "DPAD_RIGHT", 0xff54: "DPAD_DOWN",
	0xff55: "PAGE_UP", 0xff56: "PAGE_DOWN",
	0xffbe: "F1", 0xffbf: "F2", 0xffc0: "F3", 0xffc1: "F4", 0xffc2: "F5", 0xffc3: "F6", 0xffc4: "F7", 0xffc5: "F8", 0xffc6: "F9", 0xffc7: "F10", 0xffc8: "F11", 0xffc9: "F12",
	keyPlay: "play", keyNext: "next", keyPrevious: "previous", keyLouder: "louder", keyQuieter: "quieter", keyMute: "mute",
}

func (t *touch) Key(sym uint32, down bool) error {
	if m := symMods[sym]; m != 0 {
		return t.mod(m, down)
	}
	if !down {
		return nil // it is a whole one when it is pressed
	}
	if k := touchKeys[sym]; k != "" {
		return t.press(Touch{Key: k})
	}
	r := charOf(sym)
	if r == 0 {
		return nil
	}
	return t.press(Touch{Text: string(r)})
}

// charOf is the other way of symOf.
func charOf(sym uint32) rune {
	switch {
	case sym >= 0x20 && sym < 0x7f || sym >= 0xa0 && sym <= 0xff:
		return rune(sym)
	case sym > 0x01000000 && sym <= 0x0110ffff:
		return rune(sym - 0x01000000)
	}
	for r, s := range oldSyms {
		if s == sym {
			return r
		}
	}
	return 0
}

func (t *touch) press(x Touch) error {
	t.mu.Lock()
	t.alone = false
	x.Do, x.Mods = "key", t.mods
	if t.altGr && x.Code {
		x.Mods |= modAlt // it may as well be the other Alt
	}
	t.mu.Unlock()
	return t.send(x)
}

// mod notes a key that changes others. Super by itself goes to the home screen.
func (t *touch) mod(m int, down bool) error {
	t.mu.Lock()
	if down {
		t.mods |= m
		t.alone = m == modSuper
	} else {
		t.mods &^= m
	}
	home := !down && m == modSuper && t.alone
	t.mu.Unlock()
	if home {
		return t.press(Touch{Key: "super"})
	}
	return nil
}

var codeMods = map[uint16]int{42: modShift, 54: modShift, 29: modCtrl, 97: modCtrl, 56: modAlt, 100: modAlt, 125: modSuper, 126: modSuper}

// touchCodes are the keys of the kernel's list.
var touchCodes = map[uint16]string{
	1: "escape", 12: "MINUS", 13: "EQUALS", 14: "DEL", 15: "TAB", 26: "LEFT_BRACKET", 27: "RIGHT_BRACKET", 28: "ENTER",
	39: "SEMICOLON", 40: "APOSTROPHE", 41: "GRAVE", 43: "BACKSLASH", 51: "COMMA", 52: "PERIOD", 53: "SLASH", 57: "SPACE", 86: "BACKSLASH",
	55: "NUMPAD_MULTIPLY", 71: "NUMPAD_7", 72: "NUMPAD_8", 73: "NUMPAD_9", 74: "NUMPAD_SUBTRACT", 75: "NUMPAD_4", 76: "NUMPAD_5", 77: "NUMPAD_6",
	78: "NUMPAD_ADD", 79: "NUMPAD_1", 80: "NUMPAD_2", 81: "NUMPAD_3", 82: "NUMPAD_0", 83: "NUMPAD_DOT", 96: "ENTER", 98: "NUMPAD_DIVIDE",
	59: "F1", 60: "F2", 61: "F3", 62: "F4", 63: "F5", 64: "F6", 65: "F7", 66: "F8", 67: "F9", 68: "F10", 87: "F11", 88: "F12",
	102: "MOVE_HOME", 103: "DPAD_UP", 104: "PAGE_UP", 105: "DPAD_LEFT", 106: "DPAD_RIGHT", 107: "MOVE_END", 108: "DPAD_DOWN", 109: "PAGE_DOWN",
	110: "INSERT", 111: "FORWARD_DEL", 113: "mute", 114: "quieter", 115: "louder", 163: "next", 164: "play", 165: "previous", 158: "escape", 172: "super",
}

func init() {
	for _, row := range []struct {
		first uint16
		keys  string
	}{{2, "1234567890"}, {16, "QWERTYUIOP"}, {30, "ASDFGHJKL"}, {44, "ZXCVBNM"}} {
		for i, r := range row.keys {
			touchCodes[row.first+uint16(i)] = string(r)
		}
	}
}

// Typed is Code when it is known what the key types.
func (t *touch) Typed(code uint16, text string) error {
	if text == "" {
		t.mu.Lock()
		t.alone = false
		t.mu.Unlock()
		return nil
	}
	t.mu.Lock()
	shortcut := t.mods&(modCtrl|modAlt|modSuper) != 0
	t.mu.Unlock()
	if shortcut && text[0] > 0x7e { // with a Russian layout, Ctrl and C still is that
		return t.Code(code, true)
	}
	return t.press(Touch{Text: text})
}

func (t *touch) Code(code uint16, down bool) error {
	if m := codeMods[code]; m != 0 {
		if code == 100 {
			t.mu.Lock()
			t.altGr = down
			t.mu.Unlock()
			return nil
		}
		return t.mod(m, down)
	}
	if !down {
		return nil
	}
	if code == 58 { // caps lock
		t.mu.Lock()
		t.mods ^= modCaps
		t.mu.Unlock()
		return nil
	}
	if k := touchCodes[code]; k != "" {
		return t.press(Touch{Key: k, Code: true})
	}
	return nil
}
