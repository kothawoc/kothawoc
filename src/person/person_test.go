package person

import (
	"strings"
	"testing"
	"time"

	"personalsync/identity"
)

func TestStatement(t *testing.T) {
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	dev := identity.ID{1, 2, 3}
	now := time.Now()
	for _, removed := range []bool{false, true} {
		s := Sign(k, dev, removed, now)
		got, err := ParseStatement(s.String())
		if err != nil || got != s || got.Person != Of(k) || got.Device != dev || got.Removed != removed || !got.Time.Equal(now) {
			t.Error(got, err)
		}
		// No other text means the same, and no change goes unnoticed.
		text := s.String()
		for i := range text {
			c := byte('A')
			if text[i] == c {
				c = 'B'
			}
			if _, err := ParseStatement(text[:i] + string(c) + text[i+1:]); err == nil {
				t.Fatal("changed at", i)
			}
		}
		for _, bad := range []string{"", text + "A", text[:len(text)-1], text + "=", " " + text} {
			if _, err := ParseStatement(bad); err == nil {
				t.Errorf("%q", bad)
			}
		}
	}
	a, r := Sign(k, dev, false, now), Sign(k, dev, true, now)
	if a.Newer(r) || !r.Newer(a) || a.Newer(a) || !Sign(k, dev, false, now.Add(1)).Newer(r) {
		t.Error("order")
	}
}

func TestIDAndCode(t *testing.T) {
	k, _ := NewKey()
	id := Of(k)
	if got, err := Parse(id.String()); err != nil || got != id || len(id.String()) != 56 {
		t.Error(got, err)
	}
	if _, err := Parse(id.String()[1:]); err == nil {
		t.Error("too short")
	}
	c := Code(k)
	for _, s := range []string{c, strings.ToLower(c), strings.ReplaceAll(c, "-", " "), strings.ReplaceAll(strings.ReplaceAll(c, "O", "0"), "B", "8")} {
		if got, err := ParseCode(s); err != nil || !got.Equal(k) {
			t.Error(s, err)
		}
	}
	swapped := []byte(c)
	i := 0
	for swapped[i] == swapped[i+1] {
		i++
	}
	swapped[i], swapped[i+1] = swapped[i+1], swapped[i]
	if _, err := ParseCode(string(swapped)); err == nil {
		t.Error("a mistake went unnoticed")
	}
}
