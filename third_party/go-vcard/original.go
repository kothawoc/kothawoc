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
	raw       string // the value, with its escapes
}

func (f *Field) remember(line, key, raw string) {
	c := Field{Value: f.Value, Group: f.Group}
	if f.Params != nil {
		c.Params = make(Params, len(f.Params))
		for k, v := range f.Params {
			c.Params[k] = slices.Clone(v)
		}
	}
	f.orig = &original{line, key, c, raw}
}

// List returns the values of a field that has several, such as CATEGORIES. A comma
// in a value is told apart if the field was not changed since it was read.
func (f *Field) List() (l []string) {
	raw := f.Value
	if f.orig != nil {
		if _, ok := f.originalLine(f.orig.key); ok {
			raw = f.orig.raw
		}
	}
	start := 0
	for i := 0; i <= len(raw); i++ {
		if i < len(raw) && raw[i] == '\\' {
			i++
			if i < len(raw) {
				continue
			}
		}
		if i >= len(raw) || raw[i] == ',' {
			if v := strings.TrimSpace(strings.ReplaceAll(parseValue(raw[start:min(i, len(raw))]), `\;`, ";")); v != "" {
				l = append(l, v)
			}
			start = i + 1
		}
	}
	return l
}

// NewList makes a field with several values.
func NewList(key string, values []string) *Field {
	l := make([]string, len(values))
	for i, v := range values {
		l[i] = strings.ReplaceAll(formatValue(v), ";", `\;`)
	}
	f := &Field{Value: strings.Join(values, ",")}
	raw := strings.Join(l, ",")
	f.remember(key+":"+raw, key, raw)
	return f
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
