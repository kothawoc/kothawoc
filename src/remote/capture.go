package remote

import (
	"context"
	"errors"
	"os"
)

// Sides of the screen.
const (
	SideLeft  = "left"
	SideRight = "right"
	SideAbove = "above"
	SideBelow = "below"
)

// IsSide tells whether it is one of them.
func IsSide(s string) bool {
	return s == SideLeft || s == SideRight || s == SideAbove || s == SideBelow
}

// Captured is what the user of this computer does once the pointer has left it.
type Captured struct {
	// Side is set when the pointer leaves the screen there. At is where, from 0
	// at the left or the top to 1.
	Side string
	At   float64
	// Back is set when the desktop has taken the pointer back.
	Back bool
	// Event is what was done, if none of the others is set. Move, Scroll, Button
	// with Down or Up, and Code are used.
	Event Event
}

// Capture takes the mouse and the keyboard of this computer away from its
// desktop when the pointer is pushed over an edge of the screen.
type Capture interface {
	// Watch sets the edges. The pointer comes back if it is away.
	Watch(ctx context.Context, sides []string) error
	Events() <-chan Captured
	// Release brings the pointer back, to that place along the edge it left at.
	Release(at float64) error
	// Done is closed when the desktop has ended it.
	Done() <-chan struct{}
	Close() error
}

// ErrNoCapture means that this desktop has no way to do it.
var ErrNoCapture = errors.New("this desktop does not let programs share the mouse and keyboard")

// OpenCapture gets ready. The user may be asked first.
func OpenCapture(ctx context.Context) (Capture, error) {
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") != "" {
		if c, err := captureX(); err == nil {
			return c, nil
		}
	}
	return capturePortal(ctx)
}

// inside is how far from the edge the pointer comes back, so that it does not
// leave again at once.
const inside = 12

func buttonName(code int32) string {
	for name, b := range buttons {
		if buttonCodes[b] == code {
			return name
		}
	}
	return ""
}

// queue passes on events without ever blocking who has them. The desktop would
// end a program that does not read.
type queue struct {
	in, out chan Captured
}

func newQueue(done <-chan struct{}) *queue {
	q := &queue{in: make(chan Captured), out: make(chan Captured)}
	go func() {
		var l []Captured
		for {
			var out chan Captured
			var first Captured
			if len(l) > 0 {
				out, first = q.out, l[0]
			}
			select {
			case <-done:
				return
			case e := <-q.in:
				if n := len(l); n > 0 && e.Event.Move != nil && l[n-1].Event.Move != nil {
					m := l[n-1].Event.Move
					l[n-1].Event.Move = []float64{m[0] + e.Event.Move[0], m[1] + e.Event.Move[1]}
				} else {
					l = append(l, e)
				}
			case out <- first:
				l = l[1:]
			}
		}
	}()
	return q
}

func (q *queue) put(done <-chan struct{}, e Captured) {
	select {
	case q.in <- e:
	case <-done:
	}
}
