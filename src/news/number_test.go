package news

import (
	"testing"
	"time"
)

// Numbers never go back, also when the index or the posts are gone.
func TestNumbers(t *testing.T) {
	now := numbersFrom.Add(100 * time.Minute)
	s := &Store{o: Options{Now: func() time.Time { return now }}}
	g := newGroup("x")
	for want := int64(100); want < 103; want++ {
		if g.High = s.number(g); g.High != want {
			t.Error(g.High, want)
		}
	}
	now = now.Add(time.Hour)
	if n := s.number(newGroup("x")); n <= g.High {
		t.Error("used twice", n)
	}
	now = numbersFrom.Add(-time.Hour)
	if s.number(newGroup("x")) != 1 {
		t.Error("a wrong clock")
	}
}
