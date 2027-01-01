//go:build pipewire

package screen

import "personalsync/screen/pipewire"

// HasCamera says whether NewCamera can work.
const HasCamera = true

// Camera is one that other programs on this computer can use.
type Camera struct{ c *pipewire.Camera }

func NewCamera(title string) (*Camera, error) {
	c, err := pipewire.OpenCamera(nil, "personalsync-camera", title, 1280, 720)
	if err != nil {
		return nil, err
	}
	return &Camera{c}, nil
}

func (c *Camera) Show(p Picture) {
	if p.Valid() {
		c.c.Show(p.Pix, p.W, p.H, p.Stride)
	}
}

func (c *Camera) Close() { c.c.Close() }
