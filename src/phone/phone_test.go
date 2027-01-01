package phone

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"

	"personalsync/pim"
)

const ann = `
BEGIN:VCARD
VERSION:3.0
UID:1
FN:Zoë Ann
N:Smith\;Jones;Zoë;;Dr;
ORG:A\, B;Sales
TITLE:Boss
EMAIL:plain@example.org
EMAIL;TYPE=HOME,PREF:zoe@example.org
TEL;TYPE=CELL:+44 7700 900123
item1.TEL:12
item1.X-ABLabel:_$!<Boat>!$_
ADR;TYPE=HOME:;Flat 2;1 High St;Town;;AB1;UK
BDAY:19850412
X-OWN:kept
NOTE:two\nlines
PHOTO;ENCODING=b;TYPE=JPEG:/9j/4AAQSkZJRg==
END:VCARD
`

func TestContacts(t *testing.T) {
	e := start(t)
	const p = "contacts/personal/ann.vcf"
	e.write(p, ann)
	e.write("contacts/work/list.vcf", "BEGIN:VCARD\nVERSION:4.0\nKIND:group\nFN:All\nEND:VCARD\n")
	e.write("contacts/work/bad.vcf", "junk")
	e.sync()
	if n := len(e.tables["raw_contacts"]); n != 1 {
		t.Fatal(n, "contacts")
	}
	c := e.row("raw_contacts", "sourceid", p)
	name := e.row("data", "mimetype", nameKind)
	if name["data1"] != "Zoë Ann" || name["data2"] != "Zoë" || name["data3"] != "Smith;Jones" || name["data4"] != "Dr" || name["raw_contact_id"] != c["_id"] {
		t.Error(name)
	}
	if r := e.row("data", "data1", "12"); r["data2"] != "0" || r["data3"] != "Boat" {
		t.Error(r)
	}
	if r := e.row("data", "data1", "1985-04-12"); r["data2"] != "3" {
		t.Error(r)
	}
	before := e.read(p)

	// An edit only changes what it is about.
	e.row("data", "data1", "+44 7700 900123")["data1"] = "5"
	e.row("data", "data1", "plain@example.org")["data2"] = "2"
	c["dirty"] = "1"
	e.sync()
	want := strings.NewReplacer("+44 7700 900123", "5", "EMAIL:plain", "EMAIL;TYPE=WORK:plain").Replace(before)
	if got := e.read(p); sorted(got) != sorted(want) {
		t.Errorf("got\n%swant\n%s", got, want)
	}

	// Both sides at the same time, about different things.
	e.write(p, strings.Replace(e.read(p), "TITLE:Boss", "TITLE:Chief", 1))
	e.row("data", "mimetype", noteKind)["data1"] = "new note"
	e.row("data", "data1", "12")["data3"] = "Ship"
	c["dirty"] = "1"
	e.sync()
	e.has(e.read(p), "TITLE:Chief", "NOTE:new note", "X-OWN:kept", "PHOTO;ENCODING=b;TYPE=JPEG:/9j/4AAQSkZJRg==", "!Boat")
	if r := e.row("data", "mimetype", workKind); r["data4"] != "Chief" {
		t.Error(r)
	}

	// Edited again while we write it.
	e.row("data", "mimetype", noteKind)["data1"] = "first"
	c["dirty"] = "1"
	e.before = func() {
		e.before = func() { e.row("data", "mimetype", noteKind)["data1"] = "second"; c["dirty"] = "1" }
	}
	e.s.Once()
	e.has(e.read(p), "NOTE:first")
	if n := e.row("data", "mimetype", noteKind)["data1"]; n != "second" {
		t.Error("an edit was lost:", n)
	}
	e.sync()
	e.has(e.read(p), "NOTE:second")

	// A new picture, and none.
	c = e.row("raw_contacts", "sourceid", p)
	e.row("data", "mimetype", photoKind)["data15"] = base64.StdEncoding.EncodeToString([]byte("other"))
	e.photos[c["_id"]] = []byte("\xff\xd8big")
	c["dirty"] = "1"
	e.sync()
	e.has(e.read(p), "PHOTO;ENCODING=b;TYPE=JPEG:"+base64.StdEncoding.EncodeToString([]byte("\xff\xd8big")))
	delete(e.row("data", "mimetype", photoKind), "data15")
	c["dirty"] = "1"
	e.sync()
	e.has(e.read(p), "!PHOTO")

	// A new one from the phone.
	id := e.insert("raw_contacts", Row{"account_name": "PersonalSync", "account_type": "personalsync.app", "dirty": "1"})
	e.insert("data", Row{"raw_contact_id": id, "mimetype": nameKind, "data1": "Bob B", "data2": "Bob", "data3": "B"})
	e.insert("data", Row{"raw_contact_id": id, "mimetype": phoneKind, "data1": "7", "data2": "4"})
	e.insert("data", Row{"raw_contact_id": id, "mimetype": mailKind, "data2": "1"})
	e.insert("data", Row{"raw_contact_id": id, "mimetype": dateKind, "data1": "--04-12", "data2": "3"})
	e.sync()
	bob := e.row("raw_contacts", "_id", id)["sourceid"]
	e.has(e.read(bob), "FN:Bob B", "N:B;Bob;;;", "TEL;TYPE=WORK;TYPE=FAX:7", "BDAY:--0412", "!EMAIL")
	if !strings.HasPrefix(bob, "contacts/personal/") {
		t.Error(bob)
	}

	// Deleting. A change made elsewhere goes before it.
	e.row("raw_contacts", "_id", id)["deleted"] = "1"
	e.sync()
	if _, ok := e.s.Store.Stat(bob); ok {
		t.Error("still there")
	}
	e.write(p, strings.Replace(e.read(p), "TITLE:Chief", "TITLE:Queen", 1))
	c["deleted"] = "1"
	e.sync()
	if r := e.row("data", "mimetype", workKind); r["data4"] != "Queen" {
		t.Error(r)
	}

	// Emptied tables are not deletions.
	e.Close()
	e.sync()
	e.row("raw_contacts", "sourceid", p)
	// Deleted elsewhere.
	if err := e.s.Store.Remove(p, nil); err != nil {
		t.Fatal(err)
	}
	e.sync()
	if n := len(e.tables["raw_contacts"]) + len(e.tables["data"]); n != 0 {
		t.Error(n, "rows left")
	}
}

// The same detail changed here and elsewhere: the other one is not lost.
func TestClashIsKept(t *testing.T) {
	e := start(t)
	const p = "contacts/personal/ann.vcf"
	e.write(p, ann)
	e.sync()
	e.write(p, strings.Replace(e.read(p), "TITLE:Boss", "TITLE:Chief", 1))
	e.row("data", "mimetype", workKind)["data4"] = "Queen"
	e.row("raw_contacts", "sourceid", p)["dirty"] = "1"
	e.sync()
	e.has(e.read(p), "TITLE:Queen")
	l := e.s.Store.List(".conflicts")
	if len(l) != 1 {
		t.Fatal(len(l), "kept aside")
	}
	e.has(e.read(l[0].Path), "TITLE:Chief")
}

// The copies are deleted when encryption is switched.
func TestEditWithoutCopy(t *testing.T) {
	e := start(t)
	const p = "contacts/personal/ann.vcf"
	e.write(p, ann)
	e.sync()
	l, err := e.s.Copies.ReadDir(".")
	if err != nil || len(l) == 0 {
		t.Fatal(len(l), err)
	}
	for _, f := range l {
		if err := e.s.Copies.Remove(f.Name()); err != nil {
			t.Fatal(err)
		}
	}
	e.write(p, strings.Replace(e.read(p), "TITLE:Boss", "TITLE:Chief", 1))
	e.row("data", "mimetype", noteKind)["data1"] = "new note"
	e.row("raw_contacts", "sourceid", p)["dirty"] = "1"
	e.sync()
	e.has(e.read(p), "NOTE:new note")
	kept := e.s.Store.List(".conflicts")
	if len(kept) != 1 {
		t.Fatal(len(kept), "kept aside")
	}
	e.has(e.read(kept[0].Path), "TITLE:Chief")
}

func sorted(s string) string {
	l := strings.Split(s, "\n")
	for i := range l {
		for j := i; j > 0 && l[j] < l[j-1]; j-- {
			l[j], l[j-1] = l[j-1], l[j]
		}
	}
	return strings.Join(l, "\n")
}

const weekly = `
BEGIN:VCALENDAR
VERSION:2.0
PRODID:x
BEGIN:VEVENT
UID:1
DTSTAMP:20260101T000000Z
DTSTART;TZID=Europe/Berlin:20260105T090000
DTEND;TZID=Europe/Berlin:20260105T100000
RRULE:FREQ=WEEKLY
EXDATE;TZID=Europe/Berlin:20260112T090000
SUMMARY:Meeting\, weekly
X-OWN:kept
ATTENDEE;CN=Ann;PARTSTAT=ACCEPTED;X-Y=z:mailto:ann@example.org
BEGIN:VALARM
ACTION:AUDIO
TRIGGER:-PT15M
END:VALARM
BEGIN:VALARM
ACTION:DISPLAY
DESCRIPTION:late
TRIGGER:PT5M
END:VALARM
END:VEVENT
BEGIN:VEVENT
UID:1
DTSTAMP:20260101T000000Z
RECURRENCE-ID;TZID=Europe/Berlin:20260119T090000
DTSTART;TZID=Europe/Berlin:20260119T110000
DURATION:PT30M
SUMMARY:Moved
END:VEVENT
END:VCALENDAR
`

func TestCalendar(t *testing.T) {
	e := start(t)
	const p = "calendars/work/week.ics"
	e.write(p, weekly)
	e.write("calendars/work/todo.ics", "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:x\nBEGIN:VTODO\nUID:2\nDTSTAMP:20260101T000000Z\nEND:VTODO\nEND:VCALENDAR\n")
	e.write("calendars/work/color", "#112233ff\n")
	e.write("calendars/work/displayname", "Office\n")
	e.write("calendars/notes/components", "VJOURNAL\n")
	e.sync()
	if n := len(e.tables["calendars"]); n != 1 {
		t.Fatal(n, "calendars")
	}
	cal := e.row("calendars", "calendar_displayName", "Office")
	if cal["calendar_color"] != "-15654349" {
		t.Error(cal)
	}
	if n := len(e.tables["events"]); n != 2 {
		t.Fatal(n, "events")
	}
	m, x := e.row("events", "_sync_id", "week.ics"), e.row("events", "title", "Moved")
	for k, v := range map[string]string{"title": "Meeting, weekly", "dtstart": at("Europe/Berlin", "2026-01-05 09:00"), "duration": "P3600S", "dtend": "",
		"rrule": "FREQ=WEEKLY", "exdate": "20260112T080000Z", "eventTimezone": "Europe/Berlin", "hasAlarm": "1"} {
		if m[k] != v {
			t.Errorf("%s is %q, not %q", k, m[k], v)
		}
	}
	if x["original_id"] != m["_id"] || x["originalInstanceTime"] != at("Europe/Berlin", "2026-01-19 09:00") || x["dtend"] != at("Europe/Berlin", "2026-01-19 11:30") {
		t.Error(x)
	}
	if r := e.tables["reminders"]; len(r) != 1 || r[0]["minutes"] != "15" {
		t.Error(r)
	}

	// Change the title and a reminder. One more instance moves, one goes.
	id := m["_id"]
	m["title"], m["dirty"] = "Talk; new\nline", "1"
	e.insert("reminders", Row{"event_id": id, "minutes": "60", "method": "1"})
	e.row("attendees", "attendeeName", "Ann")["attendeeStatus"] = "2"
	e.insert("events", Row{"calendar_id": m["calendar_id"], "original_id": id, "original_sync_id": "week.ics", "originalInstanceTime": at("Europe/Berlin", "2026-01-26 09:00"),
		"title": "Later", "dtstart": at("Europe/Berlin", "2026-01-26 15:00"), "dtend": at("Europe/Berlin", "2026-01-26 16:00"), "eventTimezone": "Europe/Berlin", "dirty": "1"})
	x["eventStatus"], x["dirty"] = "2", "1"
	e.sync()
	got := e.read(p)
	e.has(got, `SUMMARY:Talk\; new\nline`, "X-OWN:kept", "DTSTART;TZID=Europe/Berlin:20260105T090000", "DTEND;TZID=Europe/Berlin:20260105T100000", "RRULE:FREQ=WEEKLY",
		"EXDATE:20260112T080000Z,20260119T080000Z", "TRIGGER:-PT15M", "TRIGGER:PT5M", "TRIGGER:-PT60M", "SEQUENCE:2", "!Moved",
		"RECURRENCE-ID;TZID=Europe/Berlin:20260126T090000", "SUMMARY:Later", "DTSTART;TZID=Europe/Berlin:20260126T150000", "TZID:Europe/Berlin")
	if !strings.Contains(strings.ReplaceAll(got, "\n ", ""), "PARTSTAT=DECLINED") || !strings.Contains(got, "X-Y=z") {
		t.Error(got)
	}

	// Moved to another time, as a whole day.
	m = e.row("events", "_sync_id", "week.ics")
	m["allDay"], m["dtstart"], m["duration"], m["eventTimezone"], m["rrule"], m["exdate"], m["dtend"] = "1", at("UTC", "2026-02-01 00:00"), "", "UTC", "", "", at("UTC", "2026-02-03 00:00")
	m["dirty"] = "1"
	e.delete("events", func(r Row) bool { return r["original_id"] == id })
	e.sync()
	e.has(e.read(p), "DTSTART;VALUE=DATE:20260201", "DTEND;VALUE=DATE:20260203", "!FREQ=WEEKLY", "!EXDATE", "!RECURRENCE-ID")

	// A new event, then one from elsewhere with the zone of Outlook.
	n := e.insert("events", Row{"calendar_id": m["calendar_id"], "title": "Tea", "dtstart": at("Europe/London", "2026-07-01 16:00"), "dtend": at("Europe/London", "2026-07-01 17:00"),
		"eventTimezone": "Europe/London", "availability": "1", "accessLevel": "2", "eventStatus": "1", "dirty": "1"})
	e.sync()
	tea := "calendars/work/" + e.row("events", "_id", n)["_sync_id"]
	e.has(e.read(tea), "SUMMARY:Tea", "DTSTART;TZID=Europe/London:20260701T160000", "TRANSP:TRANSPARENT", "CLASS:PRIVATE", "BEGIN:VTIMEZONE",
		"RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU", "RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU", "DTSTART:20260329T010000", "DTSTART:20261025T020000", "TZOFFSETTO:+0100")
	outlook := strings.NewReplacer("Europe/London", "GMT Standard Time", "SUMMARY:Tea", "SUMMARY:Outlook").Replace(e.read(tea))
	e.write("calendars/work/o.ics", outlook)
	e.write("calendars/work/unknown.ics", strings.NewReplacer("GMT Standard Time", "Nowhere", "+0100", "+0123").Replace(outlook))
	e.sync()
	if r := e.row("events", "_sync_id", "o.ics"); r["eventTimezone"] != "Europe/London" || r["dtstart"] != at("Europe/London", "2026-07-01 16:00") {
		t.Error(r)
	}
	for _, r := range e.tables["events"] {
		if r["_sync_id"] == "unknown.ics" {
			t.Error("shown at a wrong time", r)
		}
	}

	e.row("events", "_id", n)["deleted"] = "1"
	e.sync()
	if _, ok := e.s.Store.Stat(tea); ok {
		t.Error("still there")
	}
	// Hidden calendars stay hidden, names follow.
	cal["visible"] = "0"
	e.write("calendars/work/displayname", "Desk\n")
	e.sync()
	if cal["visible"] != "0" || cal["calendar_displayName"] != "Desk" {
		t.Error(cal)
	}
	for _, r := range e.s.Store.List("calendars") {
		e.s.Store.Remove(r.Path, nil)
	}
	e.sync()
	if len(e.tables["events"]) != 0 || len(e.tables["calendars"]) != 1 || e.tables["calendars"][0]["_sync_id"] != "personal" {
		t.Error(e.tables)
	}
}

// Each zone's own description has to be recognised, or be the same all year.
func TestZones(t *testing.T) {
	year := time.Now().Year()
	for _, name := range pim.Likely {
		l := pim.LoadZone(name)
		if l == nil {
			t.Error("no zone", name)
			continue
		}
		cal := &ical.Calendar{Component: ical.NewComponent("VCALENDAR")}
		addZone(cal, l, year)
		if name == "UTC" || name == "Africa/Casablanca" { // which changes with Ramadan
			continue
		}
		cal.Children[0].Props.SetText(ical.PropTimezoneID, "Some Standard Time")
		got, err := pim.Zone(cal, "Some Standard Time")
		if err != nil {
			t.Error(name, err)
			continue
		}
		for m := range 12 {
			at := time.Date(year, time.Month(m+1), 15, 12, 0, 0, 0, time.UTC)
			_, a := at.In(l).Zone()
			_, b := at.In(got).Zone()
			if a != b {
				t.Errorf("%s was taken for %s, which differs in month %d", name, got, m+1)
				break
			}
		}
	}
	cal := &ical.Calendar{Component: ical.NewComponent("VCALENDAR")}
	if l, err := pim.Zone(cal, "/example.org/2007_1/America/New_York"); err != nil || l.String() != "America/New_York" {
		t.Error(l, err)
	}
}

func TestDuration(t *testing.T) {
	for v, want := range map[string]time.Duration{"P1D": 24 * time.Hour, "P3600S": time.Hour, "-PT1H30M": -90 * time.Minute, "P1W": 168 * time.Hour, "+P1DT1S": 24*time.Hour + time.Second} {
		if got, err := parseDuration(v); err != nil || got != want {
			t.Errorf("%s: %v, %v", v, got, err)
		}
	}
	for _, v := range []string{"", "1D", "PT", "P1", "PX", "P1Y"} {
		if d, err := parseDuration(v); err == nil && v != "PT" {
			t.Errorf("%q is %v", v, d)
		}
	}
}

func FuzzEvent(f *testing.F) {
	f.Add([]byte(strings.ReplaceAll(strings.TrimLeft(weekly, "\n"), "\n", "\r\n")))
	f.Fuzz(func(t *testing.T, b []byte) {
		if s, err := readSeries(b, time.UTC); err == nil {
			s.change(event{values: canonical(Row{"dtstart": "0"})}, nil, time.Unix(0, 0))
		}
	})
}
