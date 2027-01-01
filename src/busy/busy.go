// Package busy finds out from a calendar when somebody has no time, and nothing
// else about it.
package busy

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"

	"personalsync/pim"
)

// mostTimes ends rules that repeat without end, such as every second.
const mostTimes = 100_000

// mostSteps is the same for rules that go by hours or less.
const mostSteps = 1_000_000

// Period is from Start until before End.
type Period struct{ Start, End time.Time }

const layout = "20060102T150405Z"

// Name is the same for the same time.
func (p Period) Name() string {
	return p.Start.UTC().Format(layout) + "-" + p.End.UTC().Format(layout)
}

// Event is a calendar file that says this and no more.
func (p Period) Event() []byte {
	from, to := p.Start.UTC().Format(layout), p.End.UTC().Format(layout)
	return []byte(strings.Join([]string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//personalsync//busy//EN", "BEGIN:VEVENT", "UID:" + p.Name() + "@busy.personalsync.invalid",
		"DTSTAMP:" + from, "DTSTART:" + from, "DTEND:" + to, "SUMMARY:Busy", "END:VEVENT", "END:VCALENDAR", "",
	}, "\r\n"))
}

// Of returns the times between from and to that the calendar files take up, in
// order. Those that touch are one, so that it does not show how many events there
// are. Days without a time, and times without a zone, are in the zone of from.
func Of(files [][]byte, from, to time.Time) []Period {
	var all []Period
	for _, b := range files {
		cal, err := ical.NewDecoder(bytes.NewReader(b)).Decode()
		if err != nil {
			continue
		}
		all = append(all, times(cal, from, to)...)
	}
	slices.SortFunc(all, func(x, y Period) int { return cmp.Or(x.Start.Compare(y.Start), x.End.Compare(y.End)) })
	var out []Period
	for _, p := range all {
		if n := len(out); n > 0 && !p.Start.After(out[n-1].End) {
			if p.End.After(out[n-1].End) {
				out[n-1].End = p.End
			}
			continue
		}
		out = append(out, p)
	}
	return out
}

type reader struct {
	cal *ical.Calendar
	loc *time.Location
}

// at reads one time. day is true if it is only a date.
func (r reader) at(p *ical.Prop, v string) (t time.Time, day bool, err error) {
	v, _, _ = strings.Cut(v, "/") // the start of a period
	if len(v) == 8 {
		t, err = time.ParseInLocation("20060102", v, r.loc)
		return t, true, err
	}
	if strings.HasSuffix(v, "Z") {
		t, err = time.Parse(layout, v)
		return t, false, err
	}
	l := r.loc
	if id := p.Params.Get(ical.PropTimezoneID); id != "" {
		if z, err := pim.Zone(r.cal, id); err == nil {
			l = z
		}
	}
	t, err = time.ParseInLocation("20060102T150405", v, l)
	return t, false, err
}

// span is an event without its repeats.
func (r reader) span(c *ical.Component) (start time.Time, end func(time.Time) time.Time, err error) {
	p := c.Props.Get(ical.PropDateTimeStart)
	if p == nil {
		return start, nil, fmt.Errorf("no start")
	}
	start, day, err := r.at(p, p.Value)
	if err != nil {
		return start, nil, err
	}
	days, length := 0, time.Duration(0)
	if day {
		days = 1
	}
	if p := c.Props.Get(ical.PropDateTimeEnd); p != nil {
		e, _, err := r.at(p, p.Value)
		if err != nil {
			return start, nil, err
		}
		if day {
			days = max(1, int((e.Sub(start)+12*time.Hour)/(24*time.Hour)))
		} else {
			length = e.Sub(start)
		}
	} else if p := c.Props.Get(ical.PropDuration); p != nil {
		if length, err = p.Duration(); err != nil {
			return start, nil, err
		}
		if day {
			days, length = max(1, int(length/(24*time.Hour))), 0
		}
	}
	return start, func(t time.Time) time.Time { return t.AddDate(0, 0, days).Add(length) }, nil
}

func (r reader) list(c *ical.Component, name string, f func(time.Time)) {
	for _, p := range c.Props[name] {
		for v := range strings.SplitSeq(p.Value, ",") {
			if t, _, err := r.at(&p, v); err == nil {
				f(t)
			}
		}
	}
}

func text(c *ical.Component, name string) string {
	if p := c.Props.Get(name); p != nil {
		return strings.ToUpper(strings.TrimSpace(p.Value))
	}
	return ""
}

func taken(c *ical.Component) bool {
	return text(c, ical.PropTransparency) != "TRANSPARENT" && text(c, ical.PropStatus) != "CANCELLED"
}

// often does rules that go by hours, minutes or seconds. The library would search until
// the year 9999 for something like "every 24 hours from midnight, at 3 o'clock". Filters
// by the week of the year or the position in a list are not known here.
func often(o *rrule.ROption, unit time.Duration, from, to time.Time, f func(time.Time)) {
	if len(o.Bysetpos)+len(o.Byweekno)+len(o.Byeaster) > 0 {
		return
	}
	every := time.Duration(min(max(1, o.Interval), 1_000_000)) * unit
	t, left := o.Dtstart, o.Count
	if skip := from.Sub(t) / every; o.Count == 0 && skip > 0 {
		t = t.Add(skip * every)
	}
	minutes, seconds := []int{-1}, []int{-1} // the same as at the start
	if unit > time.Minute && len(o.Byminute) > 0 {
		minutes = slices.Sorted(slices.Values(o.Byminute))
	}
	if unit > time.Second && len(o.Bysecond) > 0 {
		seconds = slices.Sorted(slices.Values(o.Bysecond))
	}
	in := func(list []int, n ...int) bool {
		return len(list) == 0 || slices.ContainsFunc(n, func(x int) bool { return slices.Contains(list, x) })
	}
	for range mostSteps {
		if !t.Before(to) || !o.Until.IsZero() && t.After(o.Until) {
			return
		}
		lastOfMonth := time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
		lastOfYear := time.Date(t.Year(), 12, 31, 0, 0, 0, 0, time.UTC).YearDay()
		if in(o.Bymonth, int(t.Month())) && in(o.Bymonthday, t.Day(), t.Day()-lastOfMonth-1) && in(o.Byyearday, t.YearDay(), t.YearDay()-lastOfYear-1) &&
			(len(o.Byweekday) == 0 || slices.ContainsFunc(o.Byweekday, func(d rrule.Weekday) bool { return (d.Day()+1)%7 == int(t.Weekday()) })) &&
			in(o.Byhour, t.Hour()) && (unit > time.Minute || in(o.Byminute, t.Minute())) && (unit > time.Second || in(o.Bysecond, t.Second())) {
			for _, m := range minutes {
				for _, s := range seconds {
					x := t
					if m >= 0 {
						x = x.Add(time.Duration(m-x.Minute()) * time.Minute)
					}
					if s >= 0 {
						x = x.Add(time.Duration(s-x.Second()) * time.Second)
					}
					if x.Before(o.Dtstart) || !o.Until.IsZero() && x.After(o.Until) {
						continue
					}
					f(x)
					if left--; left == 0 {
						return
					}
				}
			}
		}
		t = t.Add(every)
	}
}

func times(cal *ical.Calendar, from, to time.Time) (out []Period) {
	r := reader{cal, from.Location()}
	add := func(start, end time.Time) {
		if end.After(start) && end.After(from) && start.Before(to) {
			out = append(out, Period{start, end})
		}
	}
	changed := map[string]map[int64]bool{} // by UID, the times that are said separately
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		if p := c.Props.Get(ical.PropRecurrenceID); p != nil {
			uid := text(c, ical.PropUID)
			if changed[uid] == nil {
				changed[uid] = map[int64]bool{}
			}
			if t, _, err := r.at(p, p.Value); err == nil {
				changed[uid][t.Unix()] = true
			}
		}
	}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || !taken(c) {
			continue
		}
		start, end, err := r.span(c)
		if err != nil {
			continue
		}
		rule := c.Props.Get(ical.PropRecurrenceRule)
		if c.Props.Get(ical.PropRecurrenceID) != nil {
			add(start, end(start))
			continue
		}
		skip := changed[text(c, ical.PropUID)]
		r.list(c, ical.PropExceptionDates, func(t time.Time) {
			if skip == nil {
				skip = map[int64]bool{}
			}
			skip[t.Unix()] = true
		})
		one := func(t time.Time) {
			if !skip[t.Unix()] {
				add(t, end(t))
			}
		}
		one(start)
		r.list(c, ical.PropRecurrenceDates, one)
		if rule == nil {
			continue
		}
		opt, err := rrule.StrToROptionInLocation(rule.Value, start.Location())
		if err != nil {
			continue
		}
		opt.Dtstart = start
		if unit := map[rrule.Frequency]time.Duration{rrule.HOURLY: time.Hour, rrule.MINUTELY: time.Minute, rrule.SECONDLY: time.Second}[opt.Freq]; unit > 0 {
			often(opt, unit, from.Add(start.Sub(end(start))), to, one)
			continue
		}
		rr, err := rrule.NewRRule(*opt)
		if err != nil {
			continue
		}
		next := rr.Iterator()
		for range mostTimes {
			t, ok := next()
			if !ok || !t.Before(to) {
				break
			}
			one(t)
		}
	}
	return out
}
