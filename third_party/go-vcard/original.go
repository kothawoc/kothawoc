package vcard

import (
	"slices"
	"strings"
)

// This file is an addition to the upstream project, made for personalsync. It lets
// Encoder write fields that have not been changed exactly as Decoder read them.
// Otherwise escaping is lost: "CATEGORIES:a,b" would become "CATEGORIES:a\,b".

type original struct {
	line, key string
	field     Field
}

func (f *Field) remember(line, key string) {
	c := Field{Value: f.Value, Group: f.Group}
	if f.Params != nil {
		c.Params = make(Params, len(f.Params))
		for k, v := range f.Params {
			c.Params[k] = slices.Clone(v)
		}
	}
	f.orig = &original{line, key, c}
}

// originalLine returns the line f was read from, if it is still accurate.
func (f *Field) originalLine(key string) (string, bool) {
	o := f.orig
	if o == nil || !strings.EqualFold(o.key, key) || f.Value != o.field.Value || f.Group != o.field.Group || len(f.Params) != len(o.field.Params) {
		return "", false
	}
	for k, v := range f.Params {
		if !slices.Equal(v, o.field.Params[k]) {
			return "", false
		}
	}
	return o.line, true
}
