package remote

import (
	"context"
	"os"
	"testing"
	"time"
)

// With REMOTE_TEST=1 this uses the desktop it runs on. Only for one that nobody
// works with.
func TestReal(t *testing.T) {
	if os.Getenv("REMOTE_TEST") == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	k := &kept{}
	for range 2 { // the second time with the permission of the first
		d, err := Open(ctx, k, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("has a token:", k.s != "")
		h := NewHand(d)
		for _, e := range []Event{
			{Move: []float64{-3000, -3000}}, {Move: []float64{200, 150}}, {Button: "left"}, {Text: "Hello \u20ac \u00a3 # ~ @ \" \u00e9 \u00fc"}, {Key: "left"}, {Text: "!"},
			{Key: "enter"}, {Button: "right"}, {Scroll: []float64{0, 30}}, {Key: "a", Mods: []string{"ctrl"}}, {Key: "louder"},
		} {
			if err := h.Do(e); err != nil {
				t.Error(e, err)
			}
			time.Sleep(150 * time.Millisecond)
		}
		h.Close()
	}
}
