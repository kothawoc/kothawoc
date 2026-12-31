package clipboard

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg" // some programs offer only that
	"image/png"
)

// MostPicture is how large one may be, as a PNG file.
const MostPicture = 10 << 20

const mostPixels = 50_000_000

var pictureMimes = []string{"image/png", "image/jpeg"}

// CheckPicture says whether b is a PNG file of an ordinary size.
func CheckPicture(b []byte) error {
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return errors.New("that is not a picture that can be used")
	}
	if len(b) > MostPicture || c.Width*c.Height > mostPixels {
		return errors.New("that picture is too large for the clipboard; send it as a file")
	}
	return nil
}

// GetPicture returns the picture on the clipboard as a PNG file, or nil. If there is
// text as well, that is what counts, as with cells of a table.
func GetPicture() ([]byte, error) {
	w, err := current()
	if err != nil {
		return nil, err
	}
	s, err := w.get(pictureMimes, textMimes, MostPicture)
	if err != nil || s == "" {
		return nil, err
	}
	b := []byte(s)
	c, kind, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width*c.Height > mostPixels {
		return nil, errors.New("the picture on the clipboard cannot be used")
	}
	if kind != "png" {
		p, _, err := image.Decode(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		var out bytes.Buffer
		if err := png.Encode(&out, p); err != nil {
			return nil, err
		}
		b = out.Bytes()
	}
	return b, CheckPicture(b)
}

// SetPicture puts a PNG file on the clipboard.
func SetPicture(b []byte) error {
	w, err := current()
	if err != nil {
		return err
	}
	return w.set(string(b), pictureMimes[:1])
}
