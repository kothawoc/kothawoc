package busy

import (
	"bytes"
	"fmt"
	"math/rand/v2"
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

// Whatever rule an invitation has, it takes no longer than a moment.
func TestAnyRule(t *testing.T) {
	event := func(rule string) []byte {
		return []byte(strings.Join([]string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:x", "BEGIN:VEVENT", "UID:1", "DTSTAMP:20260101T000000Z",
			"DTSTART:20260101T000000Z", "DTEND:20260101T000001Z", "RRULE:" + rule, "END:VEVENT", "END:VCALENDAR", ""}, "\r\n"))
	}
	from := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	try := func(rule string) int {
		t.Helper()
		n := make(chan int, 1)
		go func() { n <- len(Of([][]byte{event(rule)}, from, from.AddDate(0, 0, 10))) }()
		select {
		case x := <-n:
			return x
		case <-time.After(20 * time.Second):
			t.Fatal("for ever: ", rule)
			return 0
		}
	}
	for rule, n := range map[string]int{
		"FREQ=HOURLY;INTERVAL=24;BYHOUR=3":                 0,
		"FREQ=HOURLY;INTERVAL=8;BYHOUR=3,16":               10,
		"FREQ=HOURLY;INTERVAL=5;BYHOUR=3":                  2,
		"FREQ=HOURLY;INTERVAL=24;BYMINUTE=30":              10,
		"FREQ=MINUTELY;INTERVAL=60;BYMINUTE=30":            0,
		"FREQ=MINUTELY;INTERVAL=1440;BYSECOND=30":          10,
		"FREQ=SECONDLY;INTERVAL=3600;BYSECOND=30":          0,
		"FREQ=SECONDLY;INTERVAL=86400;BYHOUR=0;BYMINUTE=0": 10,
		"FREQ=HOURLY;BYHOUR=9;BYMINUTE=0,30;BYDAY=SA,SU":   8, // from Friday the 2nd
		"FREQ=HOURLY;INTERVAL=6;COUNT=8":                   4,
		"FREQ=HOURLY;BYMONTHDAY=-31,5;INTERVAL=24":         1,
		"FREQ=HOURLY;INTERVAL=12;UNTIL=20260104T120000Z":   6,
		"FREQ=DAILY;BYHOUR=3":                              10,
	} {
		if x := try(rule); x != n {
			t.Errorf("%s: %d, not %d", rule, x, n)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	list := func(name string, from, to int) string {
		if r.IntN(3) > 0 {
			return ""
		}
		s := fmt.Sprintf(";%s=%d", name, from+r.IntN(to-from+1))
		for range r.IntN(3) {
			s += fmt.Sprintf(",%d", from+r.IntN(to-from+1))
		}
		return s
	}
	for range 400 {
		rule := "FREQ=" + []string{"YEARLY", "MONTHLY", "WEEKLY", "DAILY", "HOURLY", "MINUTELY", "SECONDLY"}[r.IntN(7)]
		rule += fmt.Sprintf(";INTERVAL=%d", []int{0, 1, 2, 7, 12, 24, 60, 1440, 3600, 86400, 1 << 40}[r.IntN(11)])
		rule += list("BYMONTH", 1, 12) + list("BYMONTHDAY", -31, 31) + list("BYYEARDAY", -366, 366) + list("BYWEEKNO", -53, 53)
		rule += list("BYHOUR", 0, 23) + list("BYMINUTE", 0, 59) + list("BYSECOND", 0, 59) + list("BYSETPOS", -366, 366)
		began := time.Now()
		try(rule)
		if d := time.Since(began); d > 5*time.Second {
			t.Errorf("%s took %v", rule, d)
		}
	}
}
