package app

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"slices"
)

const (
	photoSide  = 2560 // points, of what is sent
	mostPhoto  = 64_000_000
	lookSide   = 1600 // of what is shown
	mostLook   = 4_000_000
	photoCares = 88
)

// tidyPhoto makes a photo smaller, and leaves out what cameras write into it, such as
// where it was taken. ok is false if this is no picture that can be read.
func tidyPhoto(b []byte) (out []byte, ext string, ok bool) {
	c, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || format != "jpeg" && format != "png" || c.Width < 1 || c.Height < 1 || c.Width > mostPhoto || c.Height > mostPhoto || c.Width*c.Height > mostPhoto {
		return nil, "", false
	}
	p, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", false
	}
	var w bytes.Buffer
	if format == "png" && max(c.Width, c.Height) <= photoSide {
		err = png.Encode(&w, p)
		return w.Bytes(), ".png", err == nil
	}
	turned := 1
	if format == "jpeg" {
		turned = orientation(b)
	}
	err = jpeg.Encode(&w, turn(smaller(p, photoSide), turned), &jpeg.Options{Quality: photoCares})
	return w.Bytes(), ".jpg", err == nil
}

// smaller needs little more memory than the result.
func smaller(p image.Image, side int) *image.RGBA {
	from := p.Bounds()
	pw, ph := from.Dx(), from.Dy()
	w, h := pw, ph
	if m := max(pw, ph); m > side {
		w, h = max(1, pw*side/m), max(1, ph*side/m)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if w == pw && h == ph {
		draw.Draw(out, out.Rect, image.White, image.Point{}, draw.Src)
		draw.Draw(out, out.Rect, p, from.Min, draw.Over)
		return out
	}
	strip := image.NewRGBA(image.Rect(0, 0, pw, ph/h+2))
	for y := range h {
		y0, y1 := y*ph/h, max(y*ph/h+1, (y+1)*ph/h)
		r := image.Rect(0, 0, pw, y1-y0)
		draw.Draw(strip, r, image.White, image.Point{}, draw.Src)
		draw.Draw(strip, r, p, from.Min.Add(image.Pt(0, y0)), draw.Over)
		line := average(strip.SubImage(r).(*image.RGBA), w, 1)
		copy(out.Pix[y*out.Stride:], line.Pix)
	}
	return out
}

// turn puts a picture upright, as its orientation in Exif says.
func turn(p *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return p
	}
	w, h := p.Rect.Dx(), p.Rect.Dy()
	size := image.Rect(0, 0, w, h)
	if o > 4 {
		size = image.Rect(0, 0, h, w)
	}
	out := image.NewRGBA(size)
	for y := range h {
		for x := range w {
			i := p.PixOffset(x, y)
			X, Y := x, y
			switch o {
			case 2:
				X = w - 1 - x
			case 3:
				X, Y = w-1-x, h-1-y
			case 4:
				Y = h - 1 - y
			case 5:
				X, Y = y, x
			case 6:
				X, Y = h-1-y, x
			case 7:
				X, Y = h-1-y, w-1-x
			case 8:
				X, Y = y, w-1-x
			}
			out.SetRGBA(X, Y, color.RGBA{p.Pix[i], p.Pix[i+1], p.Pix[i+2], p.Pix[i+3]})
		}
	}
	return out
}

// orientation reads that from a JPEG file. 1 is upright.
func orientation(b []byte) int {
	for i := 2; i+4 <= len(b) && b[i] == 0xff && b[i+1] != 0xda; {
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			break
		}
		d := b[i+4 : i+2+n]
		if b[i+1] == 0xe1 && bytes.HasPrefix(d, []byte("Exif\x00\x00")) {
			return exifOrientation(d[6:])
		}
		i += 2 + n
	}
	return 1
}

// forgetCamera blanks what cameras and programs write into a JPEG file, but for which
// side is up. The file keeps its length, and the picture stays as it is.
func forgetCamera(b []byte) {
	if !bytes.HasPrefix(b, []byte{0xff, 0xd8}) {
		return
	}
	up := byte(orientation(b))
	for i := 2; i+4 <= len(b) && b[i] == 0xff && b[i+1] != 0xda; {
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			break
		}
		// Exif and XMP, what Photoshop adds, and comments. Colours are in others.
		if d := b[i+4 : i+2+n]; b[i+1] == 0xe1 || b[i+1] == 0xed || b[i+1] == 0xfe {
			exif := bytes.HasPrefix(d, []byte("Exif\x00\x00"))
			clear(d)
			if small := "Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00"; exif && len(d) >= len(small)+7 {
				d[copy(d, small)] = up
			}
		}
		i += 2 + n
	}
}

func exifOrientation(d []byte) int {
	if len(d) < 8 {
		return 1
	}
	var o binary.ByteOrder = binary.LittleEndian
	if d[0] == 'M' {
		o = binary.BigEndian
	}
	at := int64(o.Uint32(d[4:]))
	if at+2 > int64(len(d)) {
		return 1
	}
	n := int64(o.Uint16(d[at:]))
	for i := range n {
		e := at + 2 + 12*i
		if e+12 > int64(len(d)) {
			break
		}
		if o.Uint16(d[e:]) == 0x112 {
			if v := int(o.Uint16(d[e+8:])); v >= 1 && v <= 8 {
				return v
			}
		}
	}
	return 1
}

var errNotVideo = errors.New("not understood")

// forgetPlace blanks what cameras write into MP4 and MOV files about the place and
// themselves. The file keeps its length, and the video stays as it is.
func forgetPlace(b []byte) error {
	if len(b) < 12 || string(b[4:8]) != "ftyp" {
		return errNotVideo
	}
	return blank(b, "")
}

func blank(b []byte, in string) error {
	for len(b) >= 8 {
		n, head := uint64(binary.BigEndian.Uint32(b)), uint64(8)
		kind := string(b[4:8])
		switch n {
		case 0:
			n = uint64(len(b))
		case 1:
			if len(b) < 16 {
				return errNotVideo
			}
			n, head = binary.BigEndian.Uint64(b[8:]), 16
		}
		if n < head || n > uint64(len(b)) {
			return errNotVideo
		}
		switch {
		case in == "" && kind == "uuid", kind == "udta", kind == "meta" && in != "":
			copy(b[4:], "free")
			clear(b[head:n])
		case kind == "moov", kind == "trak" && in == "moov":
			if err := blank(b[head:n], kind); err != nil {
				return err
			}
		}
		b = b[n:]
	}
	return nil
}

func isPicture(kind string) bool {
	return slices.Contains([]string{"image/jpeg", "image/png", "image/gif"}, kind)
}
