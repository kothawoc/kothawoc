package phone

import (
	"strings"
	"testing"
)

const invitation = `
BEGIN:VCALENDAR
VERSION:2.0
PRODID:x
BEGIN:VEVENT
UID:42
DTSTAMP:20260101T000000Z
DTSTART;TZID=Europe/Berlin:20260105T090000
DTEND;TZID=Europe/Berlin:20260105T100000
RRULE:FREQ=WEEKLY
SEQUENCE:3
SUMMARY:Meeting
ORGANIZER;CN=Olga:mailto:olga@example.com
ATTENDEE;CN=Ann;PARTSTAT=ACCEPTED:mailto:ann@example.com
ATTENDEE;CN=Me;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:me@example.org
END:VEVENT
END:VCALENDAR
`

func TestAnswers(t *testing.T) {
	e := start(t)
	var got []Answer
	e.s.Own = func() func(string) bool { return func(a string) bool { return a == "me@example.org" } }
	e.s.Answered = func(a Answer) { got = append(got, a) }
	const p = "calendars/work/x.ics"
	e.write(p, invitation)
	e.sync()
	m := e.row("events", "_sync_id", "x.ics")
	me := e.row("attendees", "attendeeName", "Me")
	if m["organizer"] != "olga@example.com" || me["attendeeEmail"] != "PersonalSync" || me["attendeeStatus"] != "3" {
		t.Fatal(m, me)
	}
	unfolded := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n ", "") }

	// Another title is no answer.
	m["title"], m["dirty"] = "My meeting", "1"
	e.sync()
	e.has(unfolded(e.read(p)), "SUMMARY:My meeting", "SEQUENCE:3", "ATTENDEE;CN=Me;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:me@example.org")
	if len(got) > 0 {
		t.Fatal(got)
	}

	me = e.row("attendees", "attendeeName", "Me")
	me["attendeeStatus"], m["dirty"] = "1", "1"
	e.sync()
	e.has(unfolded(e.read(p)), "SEQUENCE:3", "ATTENDEE;CN=Me;PARTSTAT=ACCEPTED;RSVP=TRUE:mailto:me@example.org", "ATTENDEE;CN=Ann;PARTSTAT=ACCEPTED:mailto:ann@example.com")
	if len(got) != 1 {
		t.Fatal(got)
	}
	a := got[0]
	if a.To != "olga@example.com" || a.ToName != "Olga" || a.From != "me@example.org" || a.Status != "ACCEPTED" || a.Title != "My meeting" || a.Start.Hour() != 9 {
		t.Error(a)
	}
	e.has(unfolded(string(a.Calendar)), "METHOD:REPLY", "UID:42", "SEQUENCE:3", "ATTENDEE;CN=Me;PARTSTAT=ACCEPTED:mailto:me@example.org", "ORGANIZER;CN=Olga:mailto:olga@example.com", "!Ann", "!RRULE")

	// Not to one of them. The app makes a copy for that day.
	x := e.insert("events", Row{"calendar_id": m["calendar_id"], "original_id": m["_id"], "original_sync_id": "x.ics", "originalInstanceTime": at("Europe/Berlin", "2026-01-12 09:00"),
		"title": "My meeting", "dtstart": at("Europe/Berlin", "2026-01-12 09:00"), "dtend": at("Europe/Berlin", "2026-01-12 10:00"), "eventTimezone": "Europe/Berlin", "dirty": "1"})
	e.insert("attendees", Row{"event_id": x, "attendeeName": "Ann", "attendeeEmail": "ann@example.com", "attendeeStatus": "1", "attendeeType": "1"})
	e.insert("attendees", Row{"event_id": x, "attendeeName": "Me", "attendeeEmail": "PersonalSync", "attendeeStatus": "2", "attendeeType": "1"})
	got = nil
	e.sync()
	if len(got) != 1 || got[0].Status != "DECLINED" || got[0].Start.Day() != 12 {
		t.Fatal(got)
	}
	e.has(unfolded(string(got[0].Calendar)), "RECURRENCE-ID;TZID=Europe/Berlin:20260112T090000", "SEQUENCE:3")
	e.has(unfolded(e.read(p)), "ATTENDEE;CN=Me;PARTSTAT=DECLINED:mailto:me@example.org", "ATTENDEE;CN=Me;PARTSTAT=ACCEPTED;RSVP=TRUE:mailto:me@example.org")

	// The account is removed: the guest must not get lost with the next edit.
	e.s.Own = nil
	m["title"], m["dirty"], got = "Again", "1", nil
	e.sync()
	e.has(unfolded(e.read(p)), "SUMMARY:Again", "ATTENDEE;CN=Me;PARTSTAT=ACCEPTED;RSVP=TRUE:mailto:me@example.org")
	if len(got) > 0 {
		t.Error(got)
	}
}

// What the user organizes has no answer.
func TestOwnInvitation(t *testing.T) {
	e := start(t)
	e.s.Own = func() func(string) bool { return func(a string) bool { return a != "ann@example.com" } }
	e.s.Answered = func(a Answer) { t.Error(a) }
	e.write("calendars/work/x.ics", invitation)
	e.sync()
	m := e.row("events", "_sync_id", "x.ics")
	if m["organizer"] != "PersonalSync" || e.row("attendees", "attendeeName", "Me")["attendeeEmail"] != "me@example.org" {
		t.Error(m)
	}
	m["title"], m["dirty"] = "Mine", "1"
	e.sync()
	e.has(e.read("calendars/work/x.ics"), "SUMMARY:Mine", "SEQUENCE:4")
}
