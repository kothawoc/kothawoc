package remote

import (
	"fmt"
	"math"
	"slices"
)

// Screen is where a screen is among the others, in the units of the pointer.
type Screen struct{ X, Y, W, H float64 }

func (s Screen) has(x, y float64) bool { return x >= s.X && y >= s.Y && x < s.X+s.W && y < s.Y+s.H }

// clamp gives the nearest point on it.
func (s Screen) clamp(x, y float64) (float64, float64) {
	return min(max(x, s.X), s.X+s.W-1), min(max(y, s.Y), s.Y+s.H-1)
}

// together is what all of them cover, and starts at the upper left corner.
func together(l []Screen) (all Screen) {
	for i, s := range l {
		if i == 0 {
			all = s
			continue
		}
		right, bottom := max(all.X+all.W, s.X+s.W), max(all.Y+all.H, s.Y+s.H)
		all.X, all.Y = min(all.X, s.X), min(all.Y, s.Y)
		all.W, all.H = right-all.X, bottom-all.Y
	}
	return all
}

// onScreen gives the nearest point that is on a screen. Where they differ in size, some
// places between or beside them are not.
func onScreen(l []Screen, x, y float64) (float64, float64) {
	bestX, bestY, best := x, y, math.Inf(1)
	for _, s := range l {
		sx, sy := s.clamp(x, y)
		if d := math.Hypot(sx-x, sy-y); d < best {
			bestX, bestY, best = sx, sy, d
		}
	}
	return bestX, bestY
}

// index tells which screen has the point.
func index(l []Screen, x, y float64) int {
	return max(0, slices.IndexFunc(l, func(s Screen) bool { return s.has(x, y) }))
}

// holding is how a desktop keeps a pointer on its screens when a move goes beyond the one
// it is on. GNOME's Mutter keeps it on that one, unless the move ends on another.
type holding struct {
	// KWin takes the screen nearest to where the move would end. To get there, the
	// pointer has to be pushed against the edge for more than this, which is then lost.
	kwin   bool
	edge   float64
	corner bool // holds it back much more
}

// spot is where the pointer is, and how far it was pushed against the edge.
type spot struct {
	x, y, px, py float64
	atCorner     bool
}

func (h holding) move(l []Screen, s spot, dx, dy float64) spot {
	x, y := s.x+dx, s.y+dy
	on := l[index(l, s.x, s.y)]
	if !h.kwin {
		if !slices.ContainsFunc(l, func(s Screen) bool { return s.has(x, y) }) {
			x, y = on.clamp(x, y)
		}
		return spot{x: x, y: y}
	}
	x, y = onScreen(l, x, y)
	if to := l[index(l, x, y)]; s.x > to.X && s.y > to.Y && s.x < to.X+to.W-1 && s.y < to.Y+to.H-1 {
		return spot{x: x, y: y, atCorner: s.atCorner}
	}
	ex, ey := on.clamp(x, y)
	hold, atCorner := h.edge, h.corner && min(ex-on.X, on.X+on.W-ex)+min(ey-on.Y, on.Y+on.H-ey) <= 15
	if atCorner {
		hold = 2000
	}
	if atCorner != s.atCorner {
		s.px, s.py = 0, 0
	}
	s = spot{ex, ey, s.px + x - ex, s.py + y - ey, atCorner}
	if d := math.Hypot(s.px, s.py); d > hold {
		if x, y := ex+s.px*(1-hold/d), ey+s.py*(1-hold/d); slices.ContainsFunc(l, func(s Screen) bool { return s.has(x, y) }) {
			return spot{x: x, y: y, atCorner: atCorner}
		}
		// KWin does not move it at all then. This one will not be used.
		return spot{x: math.NaN()}
	}
	return s
}

// long is beyond all screens. It is not quite diagonal, so that no two screens are
// equally far from there.
var long = [2]float64{60000, 50000}

// way gives moves that bring the pointer to a screen, wherever it was, and where it is
// then. What is left is a move on that screen, which is exact. Nobody tells programs
// where the pointer is, so the way starts with pushing it into a corner.
func (h holding) way(l []Screen, goal int) (moves [][2]float64, at spot, ok bool) {
	type state struct {
		spots []spot // where it can be
		moves [][2]float64
	}
	after := func(f state, m ...[2]float64) state {
		n := state{moves: append(slices.Clone(f.moves), m...)}
		for _, s := range f.spots {
			for _, m := range m {
				s = h.move(l, s, m[0], m[1])
			}
			if math.IsNaN(s.x) {
				return state{}
			}
			if !slices.Contains(n.spots, s) {
				n.spots = append(n.spots, s)
			}
		}
		return n
	}
	// places are some on each screen, away from its edges.
	places := func(s Screen) (l [][2]float64) {
		for n := range 9 {
			l = append(l, [2]float64{math.Round(s.X + s.W*float64(1+2*(n%3))/6), math.Round(s.Y + s.H*float64(1+2*(n/3))/6)})
		}
		return l
	}
	var f state
	for _, s := range l {
		for _, p := range places(s) {
			f.spots = append(f.spots, spot{x: p[0], y: p[1]}, spot{x: p[0], y: p[1], atCorner: true})
		}
	}
	var best state
	for n := 0; n < 50; n++ { // in KWin it goes on through the screens
		if f = after(f, long); len(f.spots) == 0 {
			break
		}
		// A step back, after which it is no longer known how far it was pushed.
		if b := after(f, [2]float64{-60, -60}); len(b.spots) > 0 && (best.spots == nil || len(b.spots) < len(best.spots)) {
			best = b
			if h.kwin { // some more, as it may have started with another push
				best = after(after(f, long, long), [2]float64{-60, -60})
			}
		}
	}
	if len(best.spots) == 0 {
		return nil, spot{}, false
	}
	todo, seen := []state{best}, map[string]bool{}
	for n := 0; len(todo) > 0 && n < 2000; n++ {
		f, todo = todo[0], todo[1:]
		if len(f.spots) == 1 && goal == index(l, f.spots[0].x, f.spots[0].y) {
			return f.moves, f.spots[0], true
		}
		add := func(n state) {
			if k := fmt.Sprint(n.spots); len(n.spots) > 0 && len(n.spots) <= len(f.spots) && !seen[k] {
				seen[k] = true
				todo = append(todo, n)
			}
		}
		for _, s := range l {
			for _, p := range places(s) {
				m := [2]float64{p[0] - f.spots[0].x, p[1] - f.spots[0].y}
				if add(after(f, m)); len(f.spots) > 1 {
					add(after(f, m, long, [2]float64{-60, -60}))
				}
			}
		}
	}
	return nil, spot{}, false
}
