package dav

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// What programs for notes send: KOrganizer, jtx Board and DAVx5, Evolution.
func TestJournals(t *testing.T) {
	e := start(t)
	const dir = "/me/calendars/personal/"
	for name, lines := range map[string][]string{
		"day":    {"DTSTART;VALUE=DATE:20260110", "SUMMARY:Diary", "DESCRIPTION:one\\, two", "CATEGORIES:Home", "CATEGORIES:Garden", "STATUS:FINAL"},
		"timed":  {"DTSTART:20260110T000000Z", "SUMMARY:Meeting", "STATUS:DRAFT", "CLASS:PRIVATE"},
		"note":   {"SUMMARY:No date", "DESCRIPTION:first", "DESCRIPTION:second", "X-OWN;X-P=\"a:b\":kept"},
		"linked": {"DTSTART:20260201T100000Z", "RELATED-TO;RELTYPE=PARENT:note", "ATTACH;ENCODING=BASE64;FMTTYPE=text/plain;VALUE=BINARY:aGk="},
	} {
		in := item("VJOURNAL", name, lines...)
		e.want(http.StatusCreated, "PUT", dir+name+".ics", in, ics...)
		out := e.want(http.StatusOK, "GET", dir+name+".ics", "")
		for _, l := range strings.Split(in, "\r\n") {
			if !strings.Contains(out, l) {
				t.Errorf("%s: %q is missing in\n%s", name, l, out)
			}
		}
	}
	find := func(filter string, want ...string) {
		t.Helper()
		b := e.want(http.StatusMultiStatus, "REPORT", dir, `<C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:prop><D:getetag/><C:calendar-data/></D:prop>
			<C:filter><C:comp-filter name="VCALENDAR"><C:comp-filter name="VJOURNAL">`+filter+`</C:comp-filter></C:comp-filter></C:filter></C:calendar-query>`,
			"Content-Type", "application/xml", "Depth", "1")
		var got []string
		for _, n := range []string{"day", "linked", "note", "timed"} {
			if strings.Contains(b, dir+n+".ics") {
				got = append(got, n)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", filter, got, want)
		}
	}
	find("", "day", "linked", "note", "timed")
	find(`<C:prop-filter name="DTSTART"><C:time-range start="20260110T000000Z" end="20260111T000000Z"/></C:prop-filter>`, "day", "timed")
	find(`<C:prop-filter name="DTSTART"><C:is-not-defined/></C:prop-filter>`, "note")
	find(`<C:prop-filter name="SUMMARY"><C:text-match>diary</C:text-match></C:prop-filter>`, "day")
	find(`<C:prop-filter name="CATEGORIES"><C:text-match>garden</C:text-match></C:prop-filter>`, "day")
	find(`<C:prop-filter name="SUMMARY"><C:text-match negate-condition="yes">diary</C:text-match></C:prop-filter>`, "note", "timed")
	find(`<C:prop-filter name="DESCRIPTION"><C:text-match>One, t</C:text-match></C:prop-filter>`, "day")
	find(`<C:prop-filter name="RELATED-TO"><C:param-filter name="RELTYPE"><C:text-match>parent</C:text-match></C:param-filter></C:prop-filter>`, "linked")
}
