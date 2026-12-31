package busy

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"personalsync/pim"
)

func event(lines ...string) []byte {
	return []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCALENDAR\r\n")
}

func one(lines ...string) []byte {
	return event("BEGIN:VEVENT\r\nUID:secret-uid\r\nDTSTAMP:20260101T000000Z\r\nSUMMARY:Secret\r\nLOCATION:Here\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VEVENT")
}

func TestOf(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 3, 23, 0, 0, 0, 0, berlin) // the clocks change on the 29th
	to := from.AddDate(0, 0, 14)
	const z = "DTSTART;TZID=Europe/Berlin:"
	for name, x := range map[string]struct {
		files [][]byte
		want  string
	}{
		"plain":    {[][]byte{one("DTSTART:20260324T100000Z", "DTEND:20260324T110000Z")}, "24T100000 24T110000"},
		"zone":     {[][]byte{one(z+"20260324T100000", "DURATION:PT30M")}, "24T090000 24T093000"},
		"floating": {[][]byte{one("DTSTART:20260324T100000", "DURATION:PT30M")}, "24T090000 24T093000"},
		"joined": {[][]byte{one("DTSTART:20260324T100000Z", "DTEND:20260324T110000Z"), one("DTSTART:20260324T110000Z", "DTEND:20260324T120000Z"),
			one("DTSTART:20260324T103000Z", "DTEND:20260324T104000Z")}, "24T100000 24T120000"},
		"day":         {[][]byte{one("DTSTART;VALUE=DATE:20260329")}, "28T230000 29T220000"},
		"free":        {[][]byte{one("DTSTART:20260324T100000Z", "DTEND:20260324T110000Z", "TRANSP:TRANSPARENT")}, ""},
		"cancelled":   {[][]byte{one("DTSTART:20260324T100000Z", "DTEND:20260324T110000Z", "STATUS:CANCELLED")}, ""},
		"no length":   {[][]byte{one("DTSTART:20260324T100000Z")}, ""},
		"outside":     {[][]byte{one("DTSTART:20250324T100000Z", "DTEND:20250324T110000Z")}, ""},
		"broken":      {[][]byte{[]byte("nonsense"), one("DTSTART:20260324T100000Z", "DTEND:20260324T110000Z")}, "24T100000 24T110000"},
		"weekly":      {[][]byte{one(z+"20250107T100000", "DURATION:PT1H", "RRULE:FREQ=WEEKLY")}, "24T090000 24T100000,31T080000 31T090000"},
		"except":      {[][]byte{one(z+"20250107T100000", "DURATION:PT1H", "RRULE:FREQ=WEEKLY", "EXDATE;TZID=Europe/Berlin:20260317T100000,20260324T100000")}, "31T080000 31T090000"},
		"and another": {[][]byte{one("DTSTART:20250107T100000Z", "DURATION:PT1H", "RDATE:20260325T100000Z")}, "25T100000 25T110000"},
		"moved": {[][]byte{event("BEGIN:VEVENT\r\nUID:a\r\nDTSTAMP:20260101T000000Z\r\n"+z+"20250107T100000\r\nDURATION:PT1H\r\nRRULE:FREQ=WEEKLY\r\nEND:VEVENT",
			"BEGIN:VEVENT\r\nUID:a\r\nDTSTAMP:20260101T000000Z\r\nRECURRENCE-ID:20260324T090000Z\r\nDTSTART:20260326T090000Z\r\nDURATION:PT1H\r\nEND:VEVENT",
			"BEGIN:VEVENT\r\nUID:a\r\nDTSTAMP:20260101T000000Z\r\nRECURRENCE-ID:20260331T080000Z\r\nDTSTART:20260331T080000Z\r\nDURATION:PT1H\r\nSTATUS:CANCELLED\r\nEND:VEVENT")},
			"26T090000 26T100000"},
	} {
		var got []string
		for _, p := range Of(x.files, from, to) {
			got = append(got, p.Start.UTC().Format("02T150405")+" "+p.End.UTC().Format("02T150405"))
			b := p.Event()
			if err := pim.Check("x.ics", b); err != nil {
				t.Error(err)
			}
			for _, secret := range []string{"ecret", "Here", "Berlin", "RRULE"} {
				if bytes.Contains(b, []byte(secret)) {
					t.Errorf("%s: it says %s", name, secret)
				}
			}
		}
		if s := strings.Join(got, ","); s != x.want {
			t.Errorf("%s: %q, want %q", name, s, x.want)
		}
	}
	start := time.Now()
	Of([][]byte{one("DTSTART:19700107T100000Z", "DURATION:PT1S", "RRULE:FREQ=SECONDLY"), one("DTSTART:19700107T100000Z", "DURATION:PT1S", "RRULE:FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=30")}, from, to)
	if d := time.Since(start); d > 5*time.Second {
		t.Error("too slow", d)
	}
}
