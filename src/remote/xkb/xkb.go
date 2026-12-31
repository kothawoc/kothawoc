// Package xkb knows which characters the keys of a keyboard layout type, with
// libxkbcommon. Import it to give that to package remote.
package xkb

/*
#cgo CFLAGS: -O2
#cgo pkg-config: xkbcommon
#include <stdlib.h>
#include <xkbcommon/xkbcommon.h>
#include <xkbcommon/xkbcommon-compose.h>

static struct xkb_keymap *from_text(struct xkb_context *c, const char *text) {
	return xkb_keymap_new_from_string(c, text, XKB_KEYMAP_FORMAT_TEXT_V1, 0);
}

static struct xkb_keymap *from_names(struct xkb_context *c, const char *rules, const char *model, const char *layout, const char *variant, const char *options) {
	struct xkb_rule_names n = {rules, model, layout, variant, options};
	return xkb_keymap_new_from_names(c, &n, 0);
}

static void quiet(struct xkb_context *c) { xkb_context_set_log_level(c, XKB_LOG_LEVEL_CRITICAL); }
*/
import "C"

import (
	"cmp"
	"errors"
	"os"
	"sync"
	"unsafe"

	"personalsync/remote"
)

func init() { remote.NewLayout = New }

type layout struct {
	mu      sync.Mutex
	c       *C.struct_xkb_context
	m       *C.struct_xkb_keymap
	s       *C.struct_xkb_state
	table   *C.struct_xkb_compose_table // may be missing
	compose *C.struct_xkb_compose_state
	group   int  // as told by Group
	told    bool // the desktop tells about modifiers, so they are not counted here
}

// New makes one from the text of a keymap, or else from its names: rules, model,
// layout, variant and options.
func New(text string, names []string) (remote.Layout, error) {
	l := &layout{c: C.xkb_context_new(0)}
	if l.c == nil {
		return nil, errors.New("no memory")
	}
	C.quiet(l.c)
	str := func(s string) *C.char { return C.CString(s) }
	if text != "" {
		t := str(text)
		l.m = C.from_text(l.c, t)
		C.free(unsafe.Pointer(t))
	} else {
		var n [5]*C.char
		for i := range n {
			s := ""
			if i < len(names) {
				s = names[i]
			}
			n[i] = str(s)
			defer C.free(unsafe.Pointer(n[i]))
		}
		l.m = C.from_names(l.c, n[0], n[1], n[2], n[3], n[4])
	}
	if l.m == nil {
		l.Close()
		return nil, errors.New("the keyboard layout cannot be read")
	}
	if l.s = C.xkb_state_new(l.m); l.s == nil {
		l.Close()
		return nil, errors.New("no memory")
	}
	where := str(cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_CTYPE"), os.Getenv("LANG"), "C.UTF-8"))
	defer C.free(unsafe.Pointer(where))
	if l.table = C.xkb_compose_table_new_from_locale(l.c, where, 0); l.table != nil {
		l.compose = C.xkb_compose_state_new(l.table, 0)
	}
	return l, nil
}

func (l *layout) Key(code uint16, down bool) (text string, dead bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.s == nil {
		return "", false
	}
	k := C.xkb_keycode_t(code) + 8
	if !l.told {
		defer func() {
			d := uint32(C.XKB_KEY_UP)
			if down {
				d = C.XKB_KEY_DOWN
			}
			C.xkb_state_update_key(l.s, k, d)
		}()
	}
	if !down {
		return "", false
	}
	sym := C.xkb_state_key_get_one_sym(l.s, k)
	if l.compose != nil && C.xkb_compose_state_feed(l.compose, sym) == C.XKB_COMPOSE_FEED_ACCEPTED {
		switch C.xkb_compose_state_get_status(l.compose) {
		case C.XKB_COMPOSE_COMPOSING:
			return "", true
		case C.XKB_COMPOSE_CANCELLED:
			C.xkb_compose_state_reset(l.compose)
			return "", true
		case C.XKB_COMPOSE_COMPOSED:
			var b [64]C.char
			n := C.xkb_compose_state_get_utf8(l.compose, &b[0], C.size_t(len(b)))
			C.xkb_compose_state_reset(l.compose)
			return C.GoStringN(&b[0], min(n, C.int(len(b)-1))), n == 0
		}
	}
	if r := rune(C.xkb_keysym_to_utf32(sym)); r >= 0x20 && (r < 0x7f || r >= 0xa0) {
		return string(r), false
	}
	return "", false
}

func (l *layout) Set(mods uint32, group int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.s != nil {
		l.told = true
		C.xkb_state_update_mask(l.s, C.xkb_mod_mask_t(mods), 0, 0, 0, 0, C.xkb_layout_index_t(max(0, group)))
	}
}

func (l *layout) Group(n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.s != nil && !l.told && n != l.group {
		l.group = max(0, n)
		l.renew()
	}
}

// renew makes a state in which nothing is held.
func (l *layout) renew() {
	C.xkb_state_unref(l.s)
	if l.s = C.xkb_state_new(l.m); l.s != nil {
		C.xkb_state_update_mask(l.s, 0, 0, 0, 0, 0, C.xkb_layout_index_t(l.group))
	}
}

func (l *layout) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.s != nil && !l.told {
		l.renew()
	}
	if l.compose != nil {
		C.xkb_compose_state_reset(l.compose)
	}
}

func (l *layout) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	C.xkb_compose_state_unref(l.compose)
	C.xkb_compose_table_unref(l.table)
	C.xkb_state_unref(l.s)
	C.xkb_keymap_unref(l.m)
	C.xkb_context_unref(l.c)
	l.compose, l.table, l.s, l.m, l.c = nil, nil, nil, nil, nil
}
