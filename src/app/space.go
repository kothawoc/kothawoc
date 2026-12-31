package app

import "time"

// lowSpace is when to warn. Large files are fetched until store.Reserve is left.
const lowSpace = 500 << 20

// Space is what State shows about the disk.
type Space struct {
	Free int64 `json:"free"` // -1 if it is not known
	Low  bool  `json:"low"`
}

func (a *App) free() (int64, error) {
	if a.o.Free != nil {
		return a.o.Free()
	}
	return freeSpace(a.Profile.Dir)
}

// watchSpace warns once when space runs out, and again only if there was
// clearly enough in between.
func (a *App) watchSpace() {
	every := time.Minute
	if a.o.Free != nil {
		every = 50 * time.Millisecond // a test
	}
	for {
		free, err := a.free()
		if err != nil {
			return // this system cannot tell
		}
		a.mu.Lock()
		was := a.space
		low := free < lowSpace || was.Low && free < 2*lowSpace
		a.space = Space{free, low}
		a.mu.Unlock()
		if low != was.Low {
			a.log.Warn("space on the disk", "low", low, "free", free)
			if low && a.o.Notify != nil {
				a.o.Notify(Note{ID: "space", Title: "Storage is nearly full", Text: "Large files are not fetched until there is more space."})
			}
			a.changed()
		}
		if !sleep(a.ctx, every) {
			return
		}
	}
}
