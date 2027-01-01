package tor

import (
	"testing"
	"time"
)

func TestPass(t *testing.T) {
	for range 200 {
		from := make(chan Status, 1)
		last := "starting" // the race detector sees it if somebody else still writes
		stop := pass(from, func(s Status) { time.Sleep(10 * time.Microsecond); last = s.Summary })
		from <- Status{Summary: "Done"}
		stop()
		last = "ready"
		time.Sleep(20 * time.Microsecond)
		if last != "ready" {
			t.Fatal(last)
		}
	}
}
