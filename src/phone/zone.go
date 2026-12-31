package phone

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// likely has zones to try for calendars that only describe theirs, such as those
// from Outlook, which calls it "GMT Standard Time".
var likely = strings.Fields(`Europe/London Europe/Lisbon Europe/Berlin Europe/Athens Europe/Helsinki Europe/Istanbul Europe/Moscow
	America/New_York America/Chicago America/Denver America/Phoenix America/Los_Angeles America/Anchorage Pacific/Honolulu
	America/Halifax America/St_Johns America/Toronto America/Mexico_City America/Bogota America/Sao_Paulo America/Santiago
	America/Argentina/Buenos_Aires Atlantic/Azores Africa/Lagos Africa/Cairo Africa/Johannesburg Africa/Nairobi Africa/Casablanca
	Asia/Jerusalem Asia/Beirut Asia/Dubai Asia/Tehran Asia/Kabul Asia/Karachi Asia/Kolkata Asia/Kathmandu Asia/Dhaka Asia/Yangon
	Asia/Bangkok Asia/Shanghai Asia/Singapore Asia/Tokyo Asia/Seoul Australia/Perth Australia/Darwin Australia/Adelaide
	Australia/Brisbane Australia/Sydney Pacific/Auckland Pacific/Guadalcanal Pacific/Tongatapu Pacific/Apia UTC`)

func load(name string) *time.Location {
	if name == "" || name == "Local" {
		return nil
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	return l
}

// zone finds the system's zone for a name used in a calendar.
func zone(cal *ical.Calendar, name string) (*time.Location, error) {
	if l := load(name); l != nil {
		return l, nil
	}
	for _, c := range cal.Children {
		if c.Name != ical.CompTimezone || value(c, ical.PropTimezoneID) != name {
			continue
		}
		if l := load(value(c, "X-LIC-LOCATION")); l != nil {
			return l, nil
		}
		if l := byRules(c); l != nil {
			return l, nil
		}
	}
	// Some put a prefix before it: /example.org/20070129_1/Europe/London
	p := strings.Split(name, "/")
	for i := 1; i < len(p); i++ {
		if l := load(strings.Join(p[i:], "/")); l != nil && i < len(p)-1 {
			return l, nil
		}
	}
	return nil, fmt.Errorf("unknown time zone %q", name)
}

// byRules finds a zone that has the same time as the rules say, at both ends of
// each month of this year in which they change nothing.
func byRules(c *ical.Component) *time.Location {
	type rule struct {
		month, offset int
	}
	last := map[string]rule{} // by component name, the newest
	newest := map[string]string{}
	for _, s := range c.Children {
		start, to := value(s, ical.PropDateTimeStart), value(s, ical.PropTimezoneOffsetTo)
		if len(start) < 8 || len(to) < 5 || start < newest[s.Name] {
			continue
		}
		r := rule{int(start[4]-'0')*10 + int(start[5]-'0'), 0}
		for _, part := range strings.Split(value(s, ical.PropRecurrenceRule), ";") {
			if m, ok := strings.CutPrefix(part, "BYMONTH="); ok {
				fmt.Sscan(m, &r.month)
			}
		}
		var h, m int
		if n, _ := fmt.Sscanf(to[1:5], "%2d%2d", &h, &m); n != 2 {
			continue
		}
		if r.offset = h*3600 + m*60; to[0] == '-' {
			r.offset = -r.offset
		}
		last[s.Name], newest[s.Name] = r, start
	}
	std, ok := last[ical.CompTimezoneStandard]
	if !ok {
		return nil
	}
	day, summer := last[ical.CompTimezoneDaylight]
	year := time.Now().Year()
	for _, name := range likely {
		l := load(name)
		if l == nil {
			continue
		}
		fits := true
		for m := 1; m <= 12 && fits; m++ {
			want := std.offset
			if summer {
				if m == day.month || m == std.month {
					continue // it changes in this month
				}
				between := m > day.month && m < std.month
				if day.month > std.month {
					between = m > day.month || m < std.month
				}
				if between {
					want = day.offset
				}
			}
			_, first := time.Date(year, time.Month(m), 1, 12, 0, 0, 0, l).Zone()
			_, end := time.Date(year, time.Month(m+1), 0, 12, 0, 0, 0, l).Zone()
			fits = first == want && end == want
		}
		if fits {
			return l
		}
	}
	return nil
}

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
