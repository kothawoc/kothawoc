package dav

import (
	"slices"
	"strings"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav/caldav"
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

// For calendars, the library's search takes "is not defined" for the opposite, minds
// capitals, and only looks at the first of several categories. This follows RFC
// 4791, section 9.7, and leaves only the dates of events to it.

func matchComp(f caldav.CompFilter, c *ical.Component) bool {
	if !strings.EqualFold(f.Name, c.Name) {
		return false
	}
	if !f.Start.IsZero() {
		// If it cannot tell, for example because of an unusual time zone, let
		// the program decide.
		dates := caldav.CompFilter{Name: c.Name, Start: f.Start, End: f.End}
		if ok, err := caldav.Match(dates, &caldav.CalendarObject{Data: &ical.Calendar{Component: c}}); !ok && err == nil {
			return false
		}
	}
	for _, x := range f.Comps {
		if x.IsNotDefined {
			if slices.ContainsFunc(c.Children, func(d *ical.Component) bool { return strings.EqualFold(d.Name, x.Name) }) {
				return false
			}
		} else if !slices.ContainsFunc(c.Children, func(d *ical.Component) bool { return matchComp(x, d) }) {
			return false
		}
	}
	return !slices.ContainsFunc(f.Props, func(x caldav.PropFilter) bool { return !matchProp(x, c) })
}

func matchProp(f caldav.PropFilter, c *ical.Component) bool {
	props := c.Props[strings.ToUpper(f.Name)]
	if f.IsNotDefined {
		return len(props) == 0
	}
	return slices.ContainsFunc(props, func(p ical.Prop) bool {
		return inTime(f, p) && (f.TextMatch == nil || hasText(*f.TextMatch, p.Value)) &&
			!slices.ContainsFunc(f.ParamFilter, func(x caldav.ParamFilter) bool { return !matchParam(x, p) })
	})
}

// inTime is a day wider, as in widen.
func inTime(f caldav.PropFilter, p ical.Prop) bool {
	t, err := p.DateTime(nil)
	return err != nil || (f.Start.IsZero() || !t.Before(f.Start.AddDate(0, 0, -1))) && (f.End.IsZero() || t.Before(f.End.AddDate(0, 0, 1)))
}

func matchParam(f caldav.ParamFilter, p ical.Prop) bool {
	values := p.Params[strings.ToUpper(f.Name)]
	if f.IsNotDefined || len(values) == 0 {
		return f.IsNotDefined && len(values) == 0
	}
	return f.TextMatch == nil || slices.ContainsFunc(values, func(v string) bool { return hasText(*f.TextMatch, v) })
}

var plainText = strings.NewReplacer(`\\`, `\`, `\,`, ",", `\;`, ";", `\n`, "\n", `\N`, "\n")

func hasText(m caldav.TextMatch, value string) bool {
	return strings.Contains(strings.ToLower(plainText.Replace(value)), strings.ToLower(m.Text)) != m.NegateCondition
}
