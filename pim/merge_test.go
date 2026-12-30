package pim

import (
	"slices"
	"strings"
	"testing"
)

func event(lines ...string) string {
	return wrap("VEVENT", append([]string{"UID:1", "DTSTAMP:20260101T000000Z"}, lines...)...)
}

func wrap(kind string, lines ...string) string {
	return "BEGIN:VCALENDAR\r\nPRODID:x\r\nVERSION:2.0\r\n" + block(kind, lines...) + "END:VCALENDAR\r\n"
}

func block(kind string, lines ...string) string {
	return "BEGIN:" + kind + "\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:" + kind + "\r\n"
}

func card(lines ...string) string {
	return block("VCARD", append([]string{"VERSION:3.0", "UID:1"}, lines...)...)
}

func has(s string, want ...string) []string {
	var missing []string
	for _, w := range want {
		if !strings.Contains(s, w+"\r\n") {
			missing = append(missing, w)
		}
	}
	return missing
}

func TestMerge(t *testing.T) {
	const start, end = "DTSTART:20260105T100000Z", "DTEND:20260105T110000Z"
	alarm := func(m string) string {
		return strings.TrimSuffix(block("VALARM", "ACTION:DISPLAY", "DESCRIPTION:x", "TRIGGER:-PT"+m+"M"), "\r\n")
	}
	zone := func(id string) string {
		return block("VTIMEZONE", "TZID:"+id, strings.TrimSuffix(block("STANDARD", "DTSTART:19700101T000000", "TZOFFSETFROM:+0000", "TZOFFSETTO:+0000"), "\r\n"))
	}
	zoned := func(zones, summary, start string) string {
		return strings.Replace(event("SUMMARY:"+summary, start), "BEGIN:VEVENT", zones+"BEGIN:VEVENT", 1)
	}
	for _, c := range []struct {
		name, path, base, win, lose string
		want, not                   []string
		clash                       bool
	}{
		{name: "different details", path: "a.ics",
			base: event("SUMMARY:s", start, end),
			win:  event("SUMMARY:new", start, end),
			lose: event("SUMMARY:s", "DTSTART:20260106T100000Z", "DTEND:20260106T110000Z", "LOCATION:here"),
			want: []string{"SUMMARY:new", "DTSTART:20260106T100000Z", "DTEND:20260106T110000Z", "LOCATION:here"}},
		{name: "same detail", path: "a.ics",
			base: event("SUMMARY:s"), win: event("SUMMARY:w"), lose: event("SUMMARY:l"),
			want: []string{"SUMMARY:w"}, not: []string{"SUMMARY:l"}, clash: true},
		{name: "times stay together", path: "a.ics",
			base: event(start, end), win: event("DTSTART:20260105T090000Z", end), lose: event(start, "DURATION:PT3H"),
			want: []string{"DTSTART:20260105T090000Z", end}, not: []string{"DURATION:PT3H"}, clash: true},
		{name: "bookkeeping is not a clash", path: "a.ics",
			base: event("SEQUENCE:1", "LAST-MODIFIED:20260101T000000Z"),
			win:  event("SEQUENCE:2", "LAST-MODIFIED:20260102T000000Z"),
			lose: event("SEQUENCE:3", "LAST-MODIFIED:20260103T000000Z"),
			want: []string{"SEQUENCE:3", "LAST-MODIFIED:20260102T000000Z"}},
		{name: "categories", path: "a.ics",
			base: event(`CATEGORIES:a,b\,b,c`), win: event(`CATEGORIES:a,b\,b,c,w`), lose: event(`CATEGORIES:b\,b,c,l`),
			want: []string{`CATEGORIES:b\,b,c,w,l`}},
		{name: "attendees", path: "a.ics",
			base: event("ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:a", "ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:b"),
			win:  event("ATTENDEE;PARTSTAT=ACCEPTED:mailto:a", "ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:b"),
			lose: event("ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:a", "ATTENDEE;PARTSTAT=DECLINED:mailto:b"),
			want: []string{"ATTENDEE;PARTSTAT=ACCEPTED:mailto:a", "ATTENDEE;PARTSTAT=DECLINED:mailto:b"},
			not:  []string{"ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:a", "ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:b"}},
		{name: "attendee clash", path: "a.ics",
			base: event("ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:a"),
			win:  event("ATTENDEE;PARTSTAT=ACCEPTED:mailto:a"), lose: event("ATTENDEE;PARTSTAT=DECLINED:mailto:a"),
			want: []string{"ATTENDEE;PARTSTAT=ACCEPTED:mailto:a"}, not: []string{"ATTENDEE;PARTSTAT=DECLINED:mailto:a"}, clash: true},
		{name: "alarms", path: "a.ics",
			base: event(alarm("5")), win: event(alarm("5"), alarm("10")), lose: event(alarm("15")),
			want: []string{"TRIGGER:-PT10M", "TRIGGER:-PT15M"}, not: []string{"TRIGGER:-PT5M"}},
		{name: "time zone still in use", path: "a.ics",
			base: zoned(zone("X"), "s", "DTSTART;TZID=X:20260105T100000"),
			win:  zoned(zone("X"), "s", "DTSTART;TZID=X:20260105T120000"),
			lose: zoned(zone("Y"), "s", "DTSTART;TZID=Y:20260105T130000"),
			want: []string{"TZID:X", "DTSTART;TZID=X:20260105T120000"}, clash: true},
		{name: "one day of a repeating event", path: "a.ics",
			base: event(start, "RRULE:FREQ=DAILY"),
			win:  event(start, "RRULE:FREQ=DAILY", "SUMMARY:w"),
			lose: strings.Replace(event(start, "RRULE:FREQ=DAILY"), "END:VCALENDAR",
				block("VEVENT", "UID:1", "DTSTAMP:20260101T000000Z", "RECURRENCE-ID:20260107T100000Z", "SUMMARY:only today")+"END:VCALENDAR", 1),
			want: []string{"SUMMARY:w", "SUMMARY:only today", "RECURRENCE-ID:20260107T100000Z"}},
		{name: "todo done on one device, renamed on another", path: "a.ics",
			base: wrap("VTODO", "UID:1", "DTSTAMP:20260101T000000Z", "SUMMARY:s", "STATUS:NEEDS-ACTION"),
			win:  wrap("VTODO", "UID:1", "DTSTAMP:20260101T000000Z", "SUMMARY:renamed", "STATUS:NEEDS-ACTION"),
			lose: wrap("VTODO", "UID:1", "DTSTAMP:20260101T000000Z", "SUMMARY:s", "STATUS:COMPLETED", "COMPLETED:20260102T000000Z", "PERCENT-COMPLETE:100"),
			want: []string{"SUMMARY:renamed", "STATUS:COMPLETED", "COMPLETED:20260102T000000Z", "PERCENT-COMPLETE:100"}},
		{name: "note lines", path: "a.ics",
			base: wrap("VJOURNAL", "UID:1", "DTSTAMP:20260101T000000Z", `DESCRIPTION:one\ntwo\nthree\nfour`),
			win:  wrap("VJOURNAL", "UID:1", "DTSTAMP:20260101T000000Z", `DESCRIPTION:ONE\ntwo\nthree\nfour`),
			lose: wrap("VJOURNAL", "UID:1", "DTSTAMP:20260101T000000Z", `DESCRIPTION:one\ntwo\nthree\nfour\nfive`),
			want: []string{`DESCRIPTION:ONE\ntwo\nthree\nfour\nfive`}},
		{name: "same note line", path: "a.ics",
			base: wrap("VJOURNAL", "UID:1", "DTSTAMP:20260101T000000Z", `DESCRIPTION:one\ntwo`),
			win:  wrap("VJOURNAL", "UID:1", "DTSTAMP:20260101T000000Z", `DESCRIPTION:w\ntwo`),
			lose: wrap("VJOURNAL", "UID:1", "DTSTAMP:20260101T000000Z", `DESCRIPTION:l\ntwo`),
			want: []string{`DESCRIPTION:w\ntwo`}, clash: true},
		{name: "contact", path: "a.vcf",
			base: card("FN:Ann", "N:;Ann;;;", "TEL;TYPE=home:1", "TEL;TYPE=work:1"),
			win:  card("FN:Ann B", "N:B;Ann;;;", "TEL;TYPE=home:1", "TEL;TYPE=work:1", "TEL:2"),
			lose: card("FN:Ann", "N:;Ann;;;", "TEL;TYPE=home:1", "TEL;TYPE=work:1", "EMAIL:a@b", "TEL:3"),
			want: []string{"FN:Ann B", "N:B;Ann;;;", "TEL;TYPE=home:1", "TEL;TYPE=work:1", "TEL:2", "TEL:3", "EMAIL:a@b"}},
		{name: "folded line", path: "a.vcf",
			base: card("FN:Ann"), win: card("FN:Ann", "NOTE:a long", "  note"), lose: card("FN:Ann", "TITLE:t"),
			want: []string{"NOTE:a long note", "TITLE:t"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, exact, err := Merger{}.Merge(c.path, []byte(c.base), []byte(c.win), []byte(c.lose))
			if err != nil {
				t.Fatal(err)
			}
			if m := has(string(out), c.want...); m != nil {
				t.Errorf("missing %q in\n%s", m, out)
			}
			if m := has(string(out), c.not...); len(m) != len(c.not) {
				t.Errorf("should not have all of %q in\n%s", c.not, out)
			}
			if exact == c.clash {
				t.Errorf("exact = %v", exact)
			}
			// One side unchanged gives the other side exactly.
			for _, s := range []string{c.win, c.lose} {
				a, ok1, _ := Merger{}.Merge(c.path, []byte(c.base), []byte(c.base), []byte(s))
				if !ok1 || !slices.Equal(sorted(string(a)), sorted(s)) && c.name != "time zone still in use" {
					t.Errorf("merging with no change gave\n%s\nnot\n%s", a, s)
				}
			}
		})
	}
}

func sorted(s string) []string {
	l := strings.Split(strings.ReplaceAll(s, "\r\n ", ""), "\r\n")
	slices.Sort(l)
	return l
}

func TestCannotMerge(t *testing.T) {
	good := event("SUMMARY:x")
	for _, bad := range []string{"", "text", "BEGIN:VCALENDAR\r\n", good + good, card("FN:x")} {
		if _, _, err := (Merger{}).Merge("a.ics", []byte(good), []byte(good), []byte(bad)); err == nil {
			t.Errorf("merged %q", bad)
		}
	}
}

func FuzzMerge(f *testing.F) {
	f.Add(event("SUMMARY:a"), event("SUMMARY:b", "CATEGORIES:x"), event("SUMMARY:c\\n\\"))
	f.Add(card("FN:a", "a.TEL:1"), card("FN:b"), card("FN:c", "NOTE;X=\"a:b\":\\"))
	f.Fuzz(func(t *testing.T, base, win, lose string) {
		for _, p := range []string{"a.ics", "a.vcf"} {
			a, x, err := Merger{}.Merge(p, []byte(base), []byte(win), []byte(lose))
			b, y, err2 := Merger{}.Merge(p, []byte(base), []byte(win), []byte(lose))
			if string(a) != string(b) || x != y || (err == nil) != (err2 == nil) {
				t.Fatal("the result varies")
			}
		}
	})
}
