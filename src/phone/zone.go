package phone

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// addZone describes a zone in the calendar, as the standard requires, unless it
// is there. The rules are those of the given year.
func addZone(cal *ical.Calendar, l *time.Location, year int) {
	name := l.String()
	if l == time.UTC || name == "UTC" || slices.ContainsFunc(cal.Children, func(c *ical.Component) bool {
		return c.Name == ical.CompTimezone && value(c, ical.PropTimezoneID) == name
	}) {
		return
	}
	z := ical.NewComponent(ical.CompTimezone)
	z.Props.SetText(ical.PropTimezoneID, name)
	offset := func(s int) string {
		sign := '+'
		if s < 0 {
			sign, s = '-', -s
		}
		return fmt.Sprintf("%c%02d%02d", sign, s/3600, s/60%60)
	}
	add := func(start time.Time, from, to int, summer bool, rule string) {
		kind := ical.CompTimezoneStandard
		if summer {
			kind = ical.CompTimezoneDaylight
		}
		c := ical.NewComponent(kind)
		raw(c, ical.PropDateTimeStart, start.Format("20060102T150405"))
		raw(c, ical.PropTimezoneOffsetFrom, offset(from))
		raw(c, ical.PropTimezoneOffsetTo, offset(to))
		if rule != "" {
			raw(c, ical.PropRecurrenceRule, rule)
		}
		z.Children = append(z.Children, c)
	}
	t := time.Date(year, 1, 1, 0, 0, 0, 0, l)
	for range 4 {
		_, next := t.ZoneBounds()
		if next.IsZero() || next.In(l).Year() != year {
			break
		}
		_, from := next.Add(-time.Second).In(l).Zone()
		_, to := next.In(l).Zone()
		at := next.UTC().Add(time.Duration(from) * time.Second) // the clock before the change
		week := fmt.Sprint((at.Day()-1)/7 + 1)
		if at.AddDate(0, 0, 7).Month() != at.Month() {
			week = "-1"
		}
		day := strings.ToUpper(at.Weekday().String()[:2])
		add(at, from, to, next.In(l).IsDST(), fmt.Sprintf("FREQ=YEARLY;BYMONTH=%d;BYDAY=%s%s", at.Month(), week, day))
		t = next
	}
	if len(z.Children) == 0 {
		_, o := t.Zone()
		add(time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC), o, o, false, "")
	}
	cal.Children = append([]*ical.Component{z}, cal.Children...)
}

func value(c *ical.Component, name string) string {
	if p := c.Props.Get(name); p != nil {
		return p.Value
	}
	return ""
}

func raw(c *ical.Component, name, v string) *ical.Prop {
	p := ical.NewProp(name)
	p.Value = v
	c.Props.Set(p)
	return p
}
