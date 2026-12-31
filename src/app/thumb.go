package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"slices"
	"strings"
	"time"

	"personalsync/identity"
	"personalsync/link"
)

// thumbService gives a small picture that belongs to a player or a notification.
// The extra data is its name, as in Player.Cover and AppNote.Picture. The answer is a
// JPEG file, or nothing if there is none for that device. They are asked for one by
// one, as they are much larger than all the rest.
const thumbService = "thumb@personalsync.v1"

const (
	thumbSide      = 400     // points
	mostThumb      = 200_000 // bytes
	mostArt        = 12_000_000
	mostThumbsKept = 60 // of other devices
)

// shrink makes a small JPEG file of any picture. What comes from elsewhere goes
// through it too, so that the window only gets files that were made here.
func shrink(b []byte) ([]byte, error) { return shrinkTo(b, thumbSide, mostThumb) }

func shrinkTo(b []byte, side, most int) ([]byte, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if c.Width < 1 || c.Height < 1 || c.Width > mostArt || c.Height > mostArt || c.Width*c.Height > mostArt {
		return nil, errors.New("too large")
	}
	p, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	full := image.NewRGBA(image.Rect(0, 0, p.Bounds().Dx(), p.Bounds().Dy()))
	draw.Draw(full, full.Rect, image.White, image.Point{}, draw.Src)
	draw.Draw(full, full.Rect, p, p.Bounds().Min, draw.Over)
	w, h := full.Rect.Dx(), full.Rect.Dy()
	if m := max(w, h); m > side {
		w, h = max(1, w*side/m), max(1, h*side/m)
		full = average(full, w, h)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, full, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	if out.Len() > most {
		return nil, errors.New("too large")
	}
	return out.Bytes(), nil
}

// average makes a picture smaller.
func average(p *image.RGBA, w, h int) *image.RGBA {
	out, pw, ph := image.NewRGBA(image.Rect(0, 0, w, h)), p.Rect.Dx(), p.Rect.Dy()
	for y := range h {
		y0, y1 := y*ph/h, max(y*ph/h+1, (y+1)*ph/h)
		for x := range w {
			x0, x1 := x*pw/w, max(x*pw/w+1, (x+1)*pw/w)
			var r, g, b, n int
			for i := y0; i < y1; i++ {
				for _, c := 0, p.Pix[i*p.Stride+4*x0:i*p.Stride+4*x1]; len(c) > 0; c = c[4:] {
					r, g, b, n = r+int(c[0]), g+int(c[1]), b+int(c[2]), n+1
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(r / n), uint8(g / n), uint8(b / n), 255})
		}
	}
	return out
}

func thumbName(s string) string {
	if b, err := hex.DecodeString(s); err != nil || len(b) != 16 {
		return ""
	}
	return strings.ToLower(s)
}

// thumb takes a picture in base64 from a player or an app, adds a small one to those
// in use and returns its name. It returns "" if it cannot be used.
func (a *App) thumb(art string, use map[string][]byte) string {
	b, err := base64.StdEncoding.DecodeString(art)
	if err != nil || len(b) == 0 {
		return ""
	}
	sum := sha256.Sum256(b)
	name := hex.EncodeToString(sum[:16])
	a.mu.Lock()
	small := a.thumbs[name]
	a.mu.Unlock()
	if small == nil && use[name] == nil {
		if small, err = shrink(b); err != nil {
			a.log.Debug("picture not used", "err", err)
			return ""
		}
	}
	if small != nil {
		use[name] = small
	}
	return name
}

// offerThumbs keeps the pictures in use, and only those. a.mu is held.
func (a *App) offerThumbs(use map[string][]byte) {
	all := map[string][]byte{}
	keep := func(name string) {
		if b := use[name]; b != nil {
			all[name] = b
		} else if b := a.thumbs[name]; b != nil {
			all[name] = b
		}
	}
	for _, p := range a.players {
		keep(p.Cover)
	}
	for _, n := range a.appNotes {
		keep(n.Picture)
	}
	a.thumbs = all
}

// thumbFor returns a picture, if that device may see what it belongs to.
func (a *App) thumbFor(id, name string) []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	may := slices.Contains(a.rules.Media, id) && slices.ContainsFunc(a.players, func(p Player) bool { return p.Cover == name })
	if slices.Contains(a.rules.Mirror, id) {
		for key, n := range a.appNotes {
			may = may || n.Picture == name && !a.rules.Apps[appOf(key)].Hide
		}
	}
	if !may {
		return nil
	}
	return a.thumbs[name]
}

func (a *App) receiveThumb(l *link.Link, ch link.Channel, extra []byte) {
	if name := thumbName(string(extra)); name != "" {
		ch.Write(a.thumbFor(l.Peer.Onion(), name))
	}
}

// thumbOf fetches a picture from another device.
func (a *App) thumbOf(id, name string, wait time.Duration) ([]byte, error) {
	if err := a.trusted(id); err != nil {
		return nil, err
	}
	if name = thumbName(name); name == "" {
		return nil, errors.New("not understood")
	}
	a.mu.Lock()
	b := a.seen[id+name]
	a.mu.Unlock()
	if b != nil {
		return b, nil
	}
	d, _ := identity.ParseOnion(id)
	ch, err := a.node.Open(d, thumbService, []byte(name))
	if err != nil {
		return nil, a.named(d, err)
	}
	defer ch.Close()
	defer time.AfterFunc(wait, func() { ch.Close() }).Stop()
	if b, err = io.ReadAll(io.LimitReader(ch, mostThumb+1)); err != nil {
		return nil, err
	}
	if len(b) > mostThumb {
		return nil, errors.New("too large")
	}
	if len(b) == 0 {
		return nil, errors.New("that picture is gone")
	}
	if b, err = shrink(b); err != nil {
		return nil, fmt.Errorf("that picture cannot be used: %w", err)
	}
	a.mu.Lock()
	if len(a.seen) >= mostThumbsKept {
		clear(a.seen)
	}
	a.seen[id+name] = b
	a.mu.Unlock()
	return b, nil
}
