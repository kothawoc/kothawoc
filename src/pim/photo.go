package pim

import (
	"bytes"
	"encoding/base64"
	"strings"

	"github.com/emersion/go-vcard"
)

// Photo returns a contact's picture, if it is inside.
func Photo(c vcard.Card) []byte {
	v := c.PreferredValue(vcard.FieldPhoto)
	if strings.HasPrefix(v, "data:") {
		_, v, _ = strings.Cut(v, ",")
	}
	b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(v), ""))
	if err != nil {
		return nil // likely a link
	}
	return b
}

// SetPhoto replaces the picture. Without one it is removed.
func SetPhoto(c vcard.Card, b []byte) {
	delete(c, vcard.FieldPhoto)
	if len(b) == 0 {
		return
	}
	text, png := base64.StdEncoding.EncodeToString(b), bytes.HasPrefix(b, []byte("\x89PNG"))
	if strings.HasPrefix(c.Value(vcard.FieldVersion), "4") {
		t := "image/jpeg"
		if png {
			t = "image/png"
		}
		c.Add(vcard.FieldPhoto, &vcard.Field{Value: "data:" + t + ";base64," + text})
		return
	}
	t := "JPEG"
	if png {
		t = "PNG"
	}
	c.Add(vcard.FieldPhoto, &vcard.Field{Value: text, Params: vcard.Params{"ENCODING": {"b"}, vcard.ParamType: {t}}})
}
