// Package screen takes pictures of this computer's screen, to show it on another
// device.
package screen

import (
	"context"
	"errors"
	"os"

	"personalsync/remote"
)

// Picture is what is on a screen: four bytes for each point, blue, green, red and
// one without meaning.
type Picture struct {
	W, H, Stride int
	Pix          []byte
}

// Valid says whether the numbers fit together.
func (p Picture) Valid() bool {
	return p.W > 0 && p.H > 0 && p.W <= mostSide && p.H <= mostSide && p.Stride >= 4*p.W && len(p.Pix) >= p.Stride*(p.H-1)+4*p.W
}

const mostSide = 16383 // more does not fit in VP8

// Source is a screen that is shown.
type Source interface {
	// Grab returns the picture of now, and whether it is another one than the last
	// time. It may be used until Grab is called again. Before there is any picture,
	// it is empty.
	Grab() (p Picture, changed bool, err error)
	// Done is closed when the desktop ended it.
	Done() <-chan struct{}
	Close() error
}

// ErrNone means that this computer has no screen that can be shown.
var ErrNone = errors.New("this computer has no screen that can be shown")

// Possible says whether Open may work.
func Possible() bool {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return hasPortal
	}
	return os.Getenv("DISPLAY") != ""
}

// Open starts to look at the screen. On Wayland the desktop asks the user first,
// unless t has its permission from the last time.
func Open(ctx context.Context, t remote.Tokens) (Source, error) {
	switch {
	case !Possible():
		return nil, ErrNone
	case os.Getenv("WAYLAND_DISPLAY") != "":
		return openPortal(ctx, t)
	}
	return openX()
}
