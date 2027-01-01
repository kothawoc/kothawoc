//go:build pipewire

package screen

import (
	"os"
	"testing"
	"time"
)

// Run by hand with a program that looks: SHOW_CAMERA=10s, and PIPEWIRE_RUNTIME_DIR.
func TestCamera(t *testing.T) {
	d, err := time.ParseDuration(os.Getenv("SHOW_CAMERA"))
	if err != nil {
		t.Skip("needs a PipeWire")
	}
	c, err := NewCamera("Pixel")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// High, as of a phone held upright: left half red, right half blue.
	p := Picture{W: 360, H: 640, Stride: 1440, Pix: make([]byte, 1440*640)}
	for i := 0; i < len(p.Pix); i += 4 {
		if i/4%360 < 180 {
			p.Pix[i+2] = 255
		} else {
			p.Pix[i] = 255
		}
	}
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(40 * time.Millisecond) {
		c.Show(p)
	}
}
