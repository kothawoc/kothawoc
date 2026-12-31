package pim

import (
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// Likely has zones to try for calendars that only describe theirs, such as those
// from Outlook, which calls it "GMT Standard Time".
var Likely = strings.Fields(`Europe/London Europe/Lisbon Europe/Berlin Europe/Athens Europe/Helsinki Europe/Istanbul Europe/Moscow
	America/New_York America/Chicago America/Denver America/Phoenix America/Los_Angeles America/Anchorage Pacific/Honolulu
	America/Halifax America/St_Johns America/Toronto America/Mexico_City America/Bogota America/Sao_Paulo America/Santiago
	America/Argentina/Buenos_Aires Atlantic/Azores Africa/Lagos Africa/Cairo Africa/Johannesburg Africa/Nairobi Africa/Casablanca
	Asia/Jerusalem Asia/Beirut Asia/Dubai Asia/Tehran Asia/Kabul Asia/Karachi Asia/Kolkata Asia/Kathmandu Asia/Dhaka Asia/Yangon
	Asia/Bangkok Asia/Shanghai Asia/Singapore Asia/Tokyo Asia/Seoul Australia/Perth Australia/Darwin Australia/Adelaide
	Australia/Brisbane Australia/Sydney Pacific/Auckland Pacific/Guadalcanal Pacific/Tongatapu Pacific/Apia UTC`)

// LoadZone returns the system's zone of that name, or nil.
func LoadZone(name string) *time.Location {
	if name == "" || name == "Local" {
		return nil
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	return l
}

// Zone finds the system's zone for a name used in a calendar.
func Zone(cal *ical.Calendar, name string) (*time.Location, error) {
	if l := LoadZone(name); l != nil {
		return l, nil
	}
	for _, c := range cal.Children {
		if c.Name != ical.CompTimezone || value(c, ical.PropTimezoneID) != name {
			continue
		}
		if l := LoadZone(value(c, "X-LIC-LOCATION")); l != nil {
			return l, nil
		}
		if l := byRules(c); l != nil {
			return l, nil
		}
	}
	// Some put a prefix before it: /example.org/20070129_1/Europe/London
	p := strings.Split(name, "/")
	for i := 1; i < len(p); i++ {
		if l := LoadZone(strings.Join(p[i:], "/")); l != nil && i < len(p)-1 {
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
	for _, name := range Likely {
		l := LoadZone(name)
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

func value(c *ical.Component, name string) string {
	if p := c.Props.Get(name); p != nil {
		return p.Value
	}
	return ""
}
