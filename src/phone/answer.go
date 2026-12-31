package phone

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"personalsync/pim"
)

// Android's calendar apps let the user answer an invitation if one of the guests
// has the address that the calendar belongs to. The user can have several
// addresses, so the guest that is the user gets the name of our account there, and
// the real address again on the way back.

// An Answer is what the user said to an invitation.
type Answer struct {
	To, From     string // addresses
	ToName, Name string // the user's own
	Status       string // ACCEPTED, DECLINED or TENTATIVE
	Title        string
	Start        time.Time
	Day          bool   // Start is a whole day
	Calendar     []byte // the reply, as programs understand it (RFC 5546)
}

func (s *Sync) isOwn(address string) bool { return s.own != nil && s.own(address) }

// invited returns the place of the user among the guests of somebody else's event.
func (s *Sync) invited(e event) int {
	if e.organizer.mail == "" || s.isOwn(e.organizer.mail) {
		return -1
	}
	return slices.IndexFunc(e.people, func(p person) bool { return s.isOwn(p.mail) })
}

// unmask puts back the user's address, as it is in the file. Without one there,
// that guest was added by Android.
func (s *Sync) unmask(e *event, file event) {
	e.organizer = file.organizer
	e.people = slices.DeleteFunc(e.people, func(p person) bool {
		return p.mail == s.info.Account && slices.IndexFunc(file.people, func(q person) bool { return s.hidden(q, e.people) }) < 0
	})
	for i, p := range e.people {
		if p.mail == s.info.Account {
			q := file.people[slices.IndexFunc(file.people, func(q person) bool { return s.hidden(q, e.people) })]
			e.people[i].mail, e.people[i].name, e.people[i].kind = q.mail, q.name, q.kind
		}
	}
}

// hidden tells whether a guest is not in the phone's list. The accounts, and so the
// user's addresses, may have changed since it was written.
func (s *Sync) hidden(q person, l []person) bool {
	return !slices.ContainsFunc(l, func(p person) bool { return strings.EqualFold(p.mail, q.mail) })
}

// answer says how the user answered, if that is different now.
func (s *Sync) answer(c *series, comp *ical.Component, old, now event, sequence string, clock time.Time) (Answer, bool) {
	i := s.invited(now)
	if i < 0 || comp == nil {
		return Answer{}, false
	}
	me := now.people[i]
	was := "3"
	for _, p := range old.people {
		if strings.EqualFold(p.mail, me.mail) {
			was = p.status
		}
	}
	word := partstat(me.status)
	if was == me.status || word == "NEEDS-ACTION" {
		return Answer{}, false
	}
	start, day, err := c.when(comp.Props.Get(ical.PropDateTimeStart))
	if err != nil {
		return Answer{}, false
	}
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropProductID, "-//PersonalSync//Android//EN")
	cal.Props.SetText(ical.PropVersion, "2.0")
	raw(cal.Component, ical.PropMethod, "REPLY")
	e := ical.NewComponent(ical.CompEvent)
	for _, name := range []string{ical.PropUID, ical.PropRecurrenceID, ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropDuration, ical.PropSummary, ical.PropOrganizer} {
		if p := comp.Props.Get(name); p != nil {
			e.Props.Set(p)
			if id := p.Params.Get(ical.PropTimezoneID); id != "" {
				for _, z := range c.cal.Children {
					if z.Name == ical.CompTimezone && value(z, ical.PropTimezoneID) == id && !slices.Contains(cal.Children, z) {
						cal.Children = append(cal.Children, z)
					}
				}
			}
		}
	}
	raw(e, ical.PropDateTimeStamp, clock.UTC().Format(stampFormat))
	if sequence != "" {
		raw(e, ical.PropSequence, sequence)
	}
	p := raw(e, ical.PropAttendee, "mailto:"+me.mail)
	p.Params.Set(ical.ParamParticipationStatus, word)
	if me.name != "" {
		p.Params.Set(ical.ParamCommonName, me.name)
	}
	cal.Children = append(cal.Children, e)
	var b bytes.Buffer
	if ical.NewEncoder(&b).Encode(cal) != nil {
		return Answer{}, false
	}
	return Answer{To: now.organizer.mail, ToName: now.organizer.name, From: me.mail, Name: me.name, Status: word,
		Title: now.values["title"], Start: start, Day: day, Calendar: b.Bytes()}, true
}

func partstat(status string) string {
	for word, s := range statuses {
		if s == status {
			return word
		}
	}
	return "NEEDS-ACTION"
}

// edit makes the file of an event have what the phone has, and returns what the
// user answered with that.
func (s *Sync) edit(c *series, master event, instances []event, now time.Time) (b []byte, out []Answer, err error) {
	master.people = slices.Clone(master.people)
	s.unmask(&master, c.event)
	sequence, was := value(c.master, ical.PropSequence), c.event
	c.guest = s.invited(was) >= 0
	instances = slices.Clone(instances)
	before := make([]event, len(instances))
	sequences := make([]string, len(instances))
	for i := range instances {
		x := &instances[i]
		old, known := c.events[x.at]
		if !known {
			old = c.event
			sequences[i] = sequence
		} else {
			sequences[i] = value(c.over[x.at], ical.PropSequence)
		}
		before[i] = old
		x.people = slices.Clone(x.people)
		s.unmask(x, old)
	}
	if b, err = c.change(master, instances, now); err != nil {
		return nil, nil, err
	}
	if a, ok := s.answer(c, c.master, was, master, sequence, now); ok {
		out = append(out, a)
	}
	for i, x := range instances {
		if x.values["eventStatus"] == "2" {
			continue
		}
		if a, ok := s.answer(c, c.over[x.at], before[i], x, sequences[i], now); ok {
			out = append(out, a)
		}
	}
	return b, out, nil
}

// zoneOf is for a new instance.
func zoneOf(e event) *time.Location {
	if l := pim.LoadZone(e.values["eventTimezone"]); l != nil {
		return l
	}
	return time.UTC
}

func sequenceAfter(v string) string {
	n, _ := strconv.Atoi(v)
	return strconv.Itoa(n + 1)
}
