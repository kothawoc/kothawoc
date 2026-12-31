//go:build pipewire

package screen

import (
	"context"

	"personalsync/remote"
	"personalsync/screen/pipewire"
)

const hasPortal = true

type cast struct {
	c *remote.Cast
	s *pipewire.Stream
	p Picture
	n int64
}

func openPortal(ctx context.Context, t remote.Tokens) (Source, error) {
	c, err := remote.OpenCast(ctx, t)
	if err != nil {
		return nil, err
	}
	s, err := pipewire.Open(c.Remote, c.Node)
	if err != nil {
		c.Close()
		return nil, err
	}
	return &cast{c: c, s: s}, nil
}

func (c *cast) Grab() (Picture, bool, error) {
	n, w, h, err := c.s.Newest()
	if err != nil {
		return Picture{}, false, err
	}
	if n == c.n || w == 0 {
		return c.p, false, nil
	}
	if w != c.p.W || h != c.p.H {
		c.p = Picture{W: w, H: h, Stride: 4 * w, Pix: make([]byte, 4*w*h)}
	}
	if n = c.s.Copy(c.p.Pix, w, h); n < 0 {
		return Picture{}, false, nil // it just changed its size
	}
	c.n = n
	return c.p, true, nil
}

func (c *cast) Done() <-chan struct{} { return c.c.Done() }

func (c *cast) Close() error {
	c.s.Close()
	return c.c.Close()
}
