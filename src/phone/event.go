package phone

import (
	"bytes"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"personalsync/pim"
)

// eventColumns are the ones that are understood.
var eventColumns = []string{
	"title", "description", "eventLocation", "dtstart", "dtend", "duration", "eventTimezone", "allDay",
	"rrule", "rdate", "exdate", "eventStatus", "availability", "accessLevel",
}

const stampFormat = "20060102T150405Z"

// An event is one row, and those of other tables that belong to it.
type event struct {
	values    Row
	reminders []int // minutes before
	people    []person
	organizer person
	at        int64 // for a changed instance: when it would have been
}

type person struct {
	name, mail, status, kind string
}

// A series is a file with an event, and the instances of it that were changed.
type series struct {
	cal    *ical.Calendar
	master *ical.Component
	event  event
	over   map[int64]*ical.Component
	events map[int64]event
	guest  bool           // the event is somebody else's
	local  *time.Location // for times that are the same everywhere
}

// errOther means that the file has nothing for a calendar application.
var errOther = errors.New("not an event")

func readSeries(b []byte, local *time.Location) (*series, error) {
	cal, err := ical.NewDecoder(bytes.NewReader(b)).Decode()
	if err != nil {
		return nil, err
	}
	s := &series{cal: cal, over: map[int64]*ical.Component{}, events: map[int64]event{}, local: local}
	var changed []*ical.Component
	for _, c := range cal.Children {
		switch {
		case c.Name != ical.CompEvent:
		case c.Props.Get(ical.PropRecurrenceID) != nil:
			changed = append(changed, c)
		case s.master != nil:
			return nil, errors.New("more than one event in a file")
		default:
			s.master = c
		}
	}
	if s.master == nil {
		if len(changed) == 0 {
			return nil, errOther
		}
		// An invitation to only one day of something.
		s.master, changed = changed[0], changed[1:]
	}
	if s.event, err = s.read(s.master); err != nil {
		return nil, err
	}
	for _, c := range changed {
		t, _, err := s.when(c.Props.Get(ical.PropRecurrenceID))
		if err != nil {
			return nil, err
		}
		e, err := s.read(c)
		if err != nil {
			return nil, err
		}
		e.at = t.UnixMilli()
		for _, k := range []string{"rrule", "rdate", "exdate"} {
			delete(e.values, k)
		}
		s.over[e.at], s.events[e.at] = c, e
	}
	return s, nil
}

// when reads a time. Whole days are at midnight UTC, as Android has them.
func (s *series) when(p *ical.Prop) (t time.Time, day bool, err error) {
	if p == nil {
		return t, false, errors.New("no time")
	}
	return s.parseTime(p.Value, p.Params.Get(ical.PropTimezoneID))
}

func (s *series) parseTime(v, tzid string) (t time.Time, day bool, err error) {
	if len(v) == 8 {
		t, err = time.Parse("20060102", v)
		return t, true, err
	}
	if strings.HasSuffix(v, "Z") {
		t, err = time.Parse(stampFormat, v)
		return t, false, err
	}
	l := s.local
	if tzid != "" {
		if l, err = pim.Zone(s.cal, tzid); err != nil {
			return t, false, err
		}
	}
	t, err = time.ParseInLocation("20060102T150405", v, l)
	return t, false, err
}

func ms(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) }

func canonical(r Row) Row {
	out := Row{}
	for _, c := range eventColumns {
		if v := r[c]; v != "" {
			out[c] = v
		}
	}
	for c, plain := range map[string]string{"eventStatus": "1", "availability": "0", "accessLevel": "0", "allDay": "0"} {
		if out[c] == "" {
			out[c] = plain
		}
	}
	return out
}

func (s *series) read(c *ical.Component) (event, error) {
	r := Row{}
	for prop, col := range map[string]string{ical.PropSummary: "title", ical.PropDescription: "description", ical.PropLocation: "eventLocation"} {
		if p := c.Props.Get(prop); p != nil {
			r[col] = text(p)
		}
	}
	start, day, err := s.when(c.Props.Get(ical.PropDateTimeStart))
	if err != nil {
		return event{}, err
	}
	var long time.Duration
	if p := c.Props.Get(ical.PropDateTimeEnd); p != nil {
		end, _, err := s.when(p)
		if err != nil {
			return event{}, err
		}
		long = end.Sub(start)
	} else if p := c.Props.Get(ical.PropDuration); p != nil {
		if long, err = parseDuration(p.Value); err != nil {
			return event{}, err
		}
	}
	long = max(long, 0)
	if day {
		r["allDay"], r["eventTimezone"] = "1", "UTC"
		long = max(long.Truncate(24*time.Hour), 24*time.Hour)
	} else {
		r["eventTimezone"] = start.Location().String()
	}
	r["dtstart"] = ms(start)
	var rules []string
	for _, p := range c.Props.Values(ical.PropRecurrenceRule) {
		rules = append(rules, p.Value)
	}
	r["rrule"] = strings.Join(rules, "\n")
	dates, err := s.dates(c, ical.PropRecurrenceDates, start, day)
	if err != nil {
		return event{}, err
	}
	if len(dates) > 0 && r["rrule"] == "" {
		dates = addDate(dates, start) // Android would leave out the first one
	}
	r["rdate"] = strings.Join(dates, ",")
	if dates, err = s.dates(c, ical.PropExceptionDates, start, day); err != nil {
		return event{}, err
	}
	r["exdate"] = strings.Join(dates, ",")
	switch {
	case r["rrule"] == "" && r["rdate"] == "":
		r["dtend"] = ms(start.Add(long))
	case day:
		r["duration"] = fmt.Sprintf("P%dD", long/(24*time.Hour))
	default:
		r["duration"] = fmt.Sprintf("P%dS", long/time.Second)
	}
	r["eventStatus"] = map[string]string{"TENTATIVE": "0", "CANCELLED": "2"}[strings.ToUpper(value(c, ical.PropStatus))]
	if strings.EqualFold(value(c, ical.PropTransparency), "TRANSPARENT") {
		r["availability"] = "1"
	}
	r["accessLevel"] = map[string]string{"CONFIDENTIAL": "1", "PRIVATE": "2", "PUBLIC": "3"}[strings.ToUpper(value(c, ical.PropClass))]
	e := event{values: canonical(r)}
	for _, a := range c.Children {
		if m, ok := s.before(a, start, long); ok && !slices.Contains(e.reminders, m) {
			e.reminders = append(e.reminders, m)
		}
	}
	slices.Sort(e.reminders)
	if p := c.Props.Get(ical.PropOrganizer); p != nil {
		e.organizer = readPerson(p)
	}
	for i := range c.Props[ical.PropAttendee] {
		if p := readPerson(&c.Props[ical.PropAttendee][i]); p.mail != "" {
			e.people = append(e.people, p)
		}
	}
	return e, nil
}

func text(p *ical.Prop) string {
	q := *p
	q.Params = nil // whatever it says, it is text
	t, err := q.Text()
	if err != nil {
		return p.Value
	}
	return t
}

// dates gives a list such as EXDATE as Android wants it.
func (s *series) dates(c *ical.Component, name string, start time.Time, day bool) ([]string, error) {
	var out []string
	for _, p := range c.Props.Values(name) {
		for _, v := range strings.Split(p.Value, ",") {
			v, _, _ = strings.Cut(v, "/") // the start of a period
			t, whole, err := s.parseTime(v, p.Params.Get(ical.PropTimezoneID))
			if err != nil {
				return nil, err
			}
			if whole && !day { // that day, whenever it is
				y, m, d := t.Date()
				l := start.Location()
				t = time.Date(y, m, d, start.Hour(), start.Minute(), start.Second(), 0, l)
			}
			out = addDate(out, t)
		}
	}
	return out, nil
}

func addDate(l []string, t time.Time) []string {
	if v := t.UTC().Format(stampFormat); !slices.Contains(l, v) {
		l = append(l, v)
	}
	sort.Strings(l)
	return l
}

func parseDuration(v string) (time.Duration, error) {
	var out time.Duration
	s, neg := strings.CutPrefix(strings.ToUpper(strings.TrimPrefix(v, "+")), "-")
	s, ok := strings.CutPrefix(s, "P")
	n, digits := 0, 0
	for _, c := range s {
		unit := map[rune]time.Duration{'W': 7 * 24 * time.Hour, 'D': 24 * time.Hour, 'H': time.Hour, 'M': time.Minute, 'S': time.Second}[c]
		switch {
		case c >= '0' && c <= '9' && digits < 9:
			n, digits = n*10+int(c-'0'), digits+1
		case c == 'T' && digits == 0:
		case unit > 0 && digits > 0:
			out += time.Duration(n) * unit
			n, digits = 0, 0
		default:
			ok = false
		}
	}
	if !ok || digits > 0 {
		return 0, fmt.Errorf("bad duration %q", v)
	}
	if neg {
		out = -out
	}
	return out, nil
}

// before says how many minutes before the event an alarm rings. Android has
// none that ring later.
func (s *series) before(a *ical.Component, start time.Time, long time.Duration) (int, bool) {
	p := a.Props.Get(ical.PropTrigger)
	if a.Name != ical.CompAlarm || p == nil {
		return 0, false
	}
	var d time.Duration
	if t, _, err := s.parseTime(p.Value, ""); err == nil {
		d = t.Sub(start)
	} else if d, err = parseDuration(p.Value); err != nil {
		return 0, false
	} else if strings.EqualFold(p.Params.Get("RELATED"), "END") {
		d += long
	}
	return int(-d / time.Minute), d <= 0
}

var statuses = map[string]string{"ACCEPTED": "1", "DECLINED": "2", "NEEDS-ACTION": "3", "TENTATIVE": "4"}

func readPerson(p *ical.Prop) person {
	v := p.Value
	if len(v) < 7 || !strings.EqualFold(v[:7], "mailto:") || !strings.Contains(v, "@") {
		return person{}
	}
	out := person{name: p.Params.Get(ical.ParamCommonName), mail: v[7:], status: statuses[strings.ToUpper(p.Params.Get(ical.ParamParticipationStatus))], kind: "1"}
	if out.status == "" {
		out.status = "3"
	}
	if strings.EqualFold(p.Params.Get(ical.ParamRole), "OPT-PARTICIPANT") {
		out.kind = "2"
	}
	if t := p.Params.Get(ical.ParamCalendarUserType); strings.EqualFold(t, "RESOURCE") || strings.EqualFold(t, "ROOM") {
		out.kind = "3"
	}
	return out
}

func newSeries(uid string, local *time.Location, now time.Time) *series {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropProductID, "-//PersonalSync//Android//EN")
	cal.Props.SetText(ical.PropVersion, "2.0")
	s := &series{cal: cal, master: ical.NewComponent(ical.CompEvent), over: map[int64]*ical.Component{}, events: map[int64]event{}, local: local}
	s.event.values = canonical(nil)
	s.master.Props.SetText(ical.PropUID, uid)
	raw(s.master, ical.PropCreated, now.UTC().Format(stampFormat))
	raw(s.master, ical.PropDateTimeStamp, now.UTC().Format(stampFormat))
	cal.Children = append(cal.Children, s.master)
	return s
}

// change takes over what was edited on the phone: the event itself, and
// instances that were changed. An instance that is missing was not deleted.
func (s *series) change(e event, instances []event, now time.Time) ([]byte, error) {
	if err := s.write(s.master, s.event, e, now); err != nil {
		return nil, err
	}
	for _, x := range instances {
		old, known := s.events[x.at]
		c := s.over[x.at]
		if known && equal(old, x) {
			continue
		}
		at := time.UnixMilli(x.at)
		if x.values["eventStatus"] == "2" {
			if err := s.leaveOut(at, e.values["allDay"] == "1"); err != nil {
				return nil, err
			}
			s.cal.Children = slices.DeleteFunc(s.cal.Children, func(d *ical.Component) bool { return c != nil && d == c })
			s.stamp(s.master, now)
			continue
		}
		if !known {
			c = ical.NewComponent(ical.CompEvent)
			raw(c, ical.PropUID, value(s.master, ical.PropUID))
			raw(c, ical.PropDateTimeStamp, now.UTC().Format(stampFormat))
			s.setTime(c, ical.PropRecurrenceID, at.In(zoneOf(e)), e.values["allDay"] == "1")
			for _, name := range []string{ical.PropOrganizer, ical.PropSequence} {
				if p := s.master.Props.Get(name); p != nil {
					q := *p
					c.Props.Set(&q)
				}
			}
			s.cal.Children = append(s.cal.Children, c)
			s.over[x.at] = c
			old = event{values: canonical(nil)}
		}
		if err := s.write(c, old, x, now); err != nil {
			return nil, err
		}
	}
	if e.values["rrule"] == "" && e.values["rdate"] == "" && (s.event.values["rrule"] != "" || s.event.values["rdate"] != "") {
		// It no longer repeats, so there are no instances.
		s.cal.Children = slices.DeleteFunc(s.cal.Children, func(c *ical.Component) bool { return c.Props.Get(ical.PropRecurrenceID) != nil })
	}
	var b bytes.Buffer
	err := ical.NewEncoder(&b).Encode(s.cal)
	return b.Bytes(), err
}

func equal(a, b event) bool {
	return same(a.values, b.values) && slices.Equal(a.reminders, b.reminders) && slices.Equal(a.people, b.people)
}

// leaveOut says that a repeating event does not happen once.
func (s *series) leaveOut(at time.Time, day bool) error {
	e, err := s.read(s.master)
	if err != nil {
		return err
	}
	l := addDate(list(e.values["exdate"]), at)
	s.setDates(s.master, ical.PropExceptionDates, l, day)
	return nil
}

func list(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '\n' })
}

func (s *series) setDates(c *ical.Component, name string, l []string, day bool) {
	c.Props.Del(name)
	if len(l) == 0 {
		return
	}
	v := strings.Join(l, ",")
	if day {
		var days []string
		for _, d := range l {
			days = append(days, d[:8])
		}
		v = strings.Join(days, ",")
	}
	if p := raw(c, name, v); day {
		p.SetValueType(ical.ValueDate)
	}
}

func (s *series) setTime(c *ical.Component, name string, t time.Time, day bool) {
	switch {
	case day:
		raw(c, name, t.UTC().Format("20060102")).SetValueType(ical.ValueDate)
	case t.Location() == time.UTC || t.Location().String() == "UTC":
		raw(c, name, t.UTC().Format(stampFormat))
	default:
		raw(c, name, t.Format("20060102T150405")).Params.Set(ical.PropTimezoneID, t.Location().String())
		addZone(s.cal, t.Location(), t.Year())
	}
}

func (s *series) stamp(c *ical.Component, now time.Time) {
	if !s.guest { // only the organizer counts
		raw(c, ical.PropSequence, sequenceAfter(value(c, ical.PropSequence)))
	}
	raw(c, ical.PropLastModified, now.UTC().Format(stampFormat))
}

// androidDates reads a list that an application wrote: "Europe/London;2024..."
func androidDates(v string) (out []string, err error) {
	l := time.UTC
	if z, rest, ok := strings.Cut(v, ";"); ok {
		if l = pim.LoadZone(z); l == nil {
			return nil, fmt.Errorf("unknown time zone %q", z)
		}
		v = rest
	}
	for _, d := range list(v) {
		t, err := time.Parse(stampFormat, d)
		if err != nil {
			if t, err = time.Parse("20060102", d); err != nil {
				if t, err = time.ParseInLocation("20060102T150405", d, l); err != nil {
					return nil, err
				}
			}
		}
		out = addDate(out, t)
	}
	return out, nil
}

// write changes what differs between old and now.
func (s *series) write(c *ical.Component, old, now event, clock time.Time) error {
	if equal(old, now) {
		return nil
	}
	o, n := old.values, now.values
	differs := func(cols ...string) bool {
		return slices.ContainsFunc(cols, func(k string) bool { return o[k] != n[k] })
	}
	for prop, col := range map[string]string{ical.PropSummary: "title", ical.PropDescription: "description", ical.PropLocation: "eventLocation"} {
		if !differs(col) {
			continue
		}
		c.Props.Del(prop)
		if n[col] != "" {
			c.Props.SetText(prop, strings.ReplaceAll(n[col], "\r\n", "\n"))
		}
	}
	day := n["allDay"] == "1"
	at, err := strconv.ParseInt(n["dtstart"], 10, 64)
	if err != nil {
		return errors.New("an event without a start")
	}
	start := time.UnixMilli(at).UTC()
	if differs("dtstart", "dtend", "duration", "eventTimezone", "allDay") {
		if l := pim.LoadZone(n["eventTimezone"]); l != nil && !day {
			start = start.In(l)
		}
		end := start
		if v, err := strconv.ParseInt(n["dtend"], 10, 64); err == nil {
			end = time.UnixMilli(v).In(start.Location())
		} else if n["duration"] != "" {
			d, err := parseDuration(n["duration"])
			if err != nil {
				return err
			}
			end = start.Add(d)
		}
		s.setTime(c, ical.PropDateTimeStart, start, day)
		c.Props.Del(ical.PropDuration)
		c.Props.Del(ical.PropDateTimeEnd)
		if end.After(start) {
			s.setTime(c, ical.PropDateTimeEnd, end, day)
		}
	}
	if differs("rrule") {
		c.Props.Del(ical.PropRecurrenceRule)
		for _, r := range strings.Fields(n["rrule"]) {
			p := ical.NewProp(ical.PropRecurrenceRule)
			p.Value = r
			c.Props.Add(p)
		}
	}
	for col, prop := range map[string]string{"rdate": ical.PropRecurrenceDates, "exdate": ical.PropExceptionDates} {
		if !differs(col) {
			continue
		}
		l, err := androidDates(n[col])
		if err != nil {
			return err
		}
		if col == "rdate" {
			l = slices.DeleteFunc(l, func(d string) bool { return d == start.UTC().Format(stampFormat) })
		}
		s.setDates(c, prop, l, day)
	}
	word := func(col, prop string, words map[string]string) {
		if !differs(col) {
			return
		}
		c.Props.Del(prop)
		if w := words[n[col]]; w != "" {
			raw(c, prop, w)
		}
	}
	word("eventStatus", ical.PropStatus, map[string]string{"0": "TENTATIVE", "1": "CONFIRMED", "2": "CANCELLED"})
	word("availability", ical.PropTransparency, map[string]string{"1": "TRANSPARENT"})
	word("accessLevel", ical.PropClass, map[string]string{"1": "CONFIDENTIAL", "2": "PRIVATE", "3": "PUBLIC"})
	s.writeReminders(c, old.reminders, now.reminders, start)
	writePeople(c, old.people, now.people)
	s.stamp(c, clock)
	return nil
}

func (s *series) writeReminders(c *ical.Component, old, now []int, start time.Time) {
	e, err := s.read(c) // for the length, which can have changed
	if err != nil {
		return
	}
	var long time.Duration
	if end, err := strconv.ParseInt(e.values["dtend"], 10, 64); err == nil {
		long = time.UnixMilli(end).Sub(start)
	} else {
		long, _ = parseDuration(e.values["duration"])
	}
	c.Children = slices.DeleteFunc(c.Children, func(a *ical.Component) bool {
		m, ok := s.before(a, start, long)
		return ok && slices.Contains(old, m) && !slices.Contains(now, m)
	})
	for _, m := range now {
		if slices.Contains(old, m) {
			continue
		}
		a := ical.NewComponent(ical.CompAlarm)
		raw(a, ical.PropAction, "DISPLAY")
		a.Props.SetText(ical.PropDescription, "Reminder")
		raw(a, ical.PropTrigger, fmt.Sprintf("-PT%dM", m))
		c.Children = append(c.Children, a)
	}
}

func writePeople(c *ical.Component, old, now []person) {
	find := func(l []person, p person) int {
		return slices.IndexFunc(l, func(q person) bool { return strings.EqualFold(p.mail, q.mail) })
	}
	var out []ical.Prop
	for _, p := range c.Props[ical.PropAttendee] {
		q := readPerson(&p)
		if i := find(now, q); i >= 0 {
			if now[i].status != q.status {
				p.Params.Set(ical.ParamParticipationStatus, partstat(now[i].status))
			}
		} else if find(old, q) >= 0 {
			continue // removed
		}
		out = append(out, p)
	}
	for _, q := range now {
		if a, err := mail.ParseAddress(q.mail); find(old, q) >= 0 || err != nil || a.Address != q.mail {
			continue
		}
		p := ical.NewProp(ical.PropAttendee)
		p.Value = "mailto:" + q.mail
		if q.name != "" {
			p.Params.Set(ical.ParamCommonName, strings.NewReplacer(`"`, "'", "\r", "", "\n", " ").Replace(q.name))
		}
		p.Params.Set(ical.ParamParticipationStatus, partstat(q.status))
		if q.kind == "2" {
			p.Params.Set(ical.ParamRole, "OPT-PARTICIPANT")
		}
		out = append(out, *p)
	}
	delete(c.Props, ical.PropAttendee)
	if len(out) > 0 {
		c.Props[ical.PropAttendee] = out
	}
}
