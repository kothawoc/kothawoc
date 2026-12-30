package dav

import (
	"slices"
	"strings"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav/carddav"
)

// The library's own search for contacts minds capitals, and only looks at the
// first phone number or address of each. This follows RFC 6352, section 10.5.

func matchCard(q *carddav.AddressBookQuery, c vcard.Card) bool {
	if len(q.PropFilters) == 0 {
		return true
	}
	return test(q.FilterTest, q.PropFilters, func(f carddav.PropFilter) bool { return matchField(f, c) })
}

func test[T any](how carddav.FilterTest, all []T, ok func(T) bool) bool {
	if how == carddav.FilterAllOf {
		return !slices.ContainsFunc(all, func(x T) bool { return !ok(x) })
	}
	return slices.ContainsFunc(all, ok)
}

func matchField(f carddav.PropFilter, c vcard.Card) bool {
	fields := c[strings.ToUpper(f.Name)]
	if f.IsNotDefined || len(fields) == 0 {
		return f.IsNotDefined && len(fields) == 0
	}
	if len(f.TextMatches)+len(f.Params) == 0 {
		return true
	}
	return slices.ContainsFunc(fields, func(v *vcard.Field) bool {
		var checks []bool
		for _, m := range f.TextMatches {
			checks = append(checks, matchText(m, v.Value))
		}
		for _, p := range f.Params {
			values := v.Params[strings.ToUpper(p.Name)]
			switch {
			case p.IsNotDefined || len(values) == 0:
				checks = append(checks, p.IsNotDefined && len(values) == 0)
			case p.TextMatch == nil:
				checks = append(checks, true)
			default:
				checks = append(checks, slices.ContainsFunc(values, func(s string) bool { return matchText(*p.TextMatch, s) }))
			}
		}
		return test(f.Test, checks, func(b bool) bool { return b })
	})
}

func matchText(m carddav.TextMatch, value string) bool {
	value, text := strings.ToLower(value), strings.ToLower(m.Text)
	var ok bool
	switch m.MatchType {
	case carddav.MatchEquals:
		ok = value == text
	case carddav.MatchStartsWith:
		ok = strings.HasPrefix(value, text)
	case carddav.MatchEndsWith:
		ok = strings.HasSuffix(value, text)
	default:
		ok = strings.Contains(value, text)
	}
	return ok != m.NegateCondition
}
