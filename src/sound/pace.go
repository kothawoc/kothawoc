package sound

// In bits per second.
const (
	best  = 128000
	worst = 24000
)

// In packets.
const (
	many     = most / 2     // on their way: the link seems too slow
	settle   = 100          // until a change shows
	patience = 1000         // until more is tried: 20 seconds
	longWait = 30 * 60 * 50 // the same, if that often went wrong
)

// pace finds the quality that a link can carry. Tor's links differ a lot, and
// change while they are used.
type pace struct {
	rate  int
	since int // packets since the last change, or since too many were on their way
	wait  int // before more is tried
	tried bool
}

func newPace() *pace { return &pace{rate: best, wait: patience, since: settle} }

// next is asked for each packet, and is told whether too many still wait.
func (p *pace) next(crowded bool) (rate int, changed bool) {
	p.since++
	switch {
	case crowded:
		if p.since <= settle {
			break
		}
		if p.tried { // it was too much
			p.wait = min(2*p.wait, longWait)
			p.tried = false
		}
		p.since = 0
		if p.rate > worst {
			p.rate = max(worst, p.rate*2/3)
			return p.rate, true
		}
	case p.since >= p.wait && p.rate < best:
		p.rate, p.since, p.tried = min(best, p.rate*5/4), 0, true
		return p.rate, true
	}
	return p.rate, false
}
