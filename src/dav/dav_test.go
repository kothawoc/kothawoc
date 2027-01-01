package dav

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"kothawoc/identity"
	"kothawoc/pim"
	"kothawoc/store"
)

type env struct {
	t     *testing.T
	store *store.Store
	url   string
	http  webdav.HTTPClient
}

func start(t *testing.T) *env {
	t.Helper()
	s, err := store.Open(t.TempDir(), identity.ID{1}, store.Options{Merge: pim.Merger{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	srv := httptest.NewServer((&Server{Store: s}).Handler("secret"))
	t.Cleanup(srv.Close)
	return &env{t, s, srv.URL, webdav.HTTPClientWithBasicAuth(srv.Client(), User, "secret")}
}

func (e *env) do(method, path, body string, header ...string) (int, string) {
	e.t.Helper()
	r, err := http.NewRequest(method, e.url+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	resp, err := e.http.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (e *env) want(code int, method, path, body string, header ...string) string {
	e.t.Helper()
	got, b := e.do(method, path, body, header...)
	if got != code {
		e.t.Fatalf("%s %s: got %d, want %d: %s", method, path, got, code, b)
	}
	return b
}

func item(kind, uid string, lines ...string) string {
	return "BEGIN:VCALENDAR\r\nPRODID:x\r\nVERSION:2.0\r\nBEGIN:" + kind + "\r\nDTSTAMP:20260101T000000Z\r\nUID:" + uid + "\r\n" +
		strings.Join(append(lines, "END:"+kind), "\r\n") + "\r\nEND:VCALENDAR\r\n"
}

var ics = []string{"Content-Type", "text/calendar; charset=utf-8"}

func TestCalendarClient(t *testing.T) {
	e, ctx := start(t), context.Background()
	c, err := caldav.NewClient(e.http, e.url)
	if err != nil {
		t.Fatal(err)
	}
	who, err := c.FindCurrentUserPrincipal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home, err := c.FindCalendarHomeSet(ctx, who)
	if err != nil {
		t.Fatal(err)
	}
	cals, err := c.FindCalendars(ctx, home)
	if err != nil || len(cals) != 1 || cals[0].Name != "Personal" || len(cals[0].SupportedComponentSet) != 3 {
		t.Fatalf("%+v %v", cals, err)
	}
	if n := len(e.store.List("calendars")); n != 0 {
		t.Errorf("looking created %d files", n)
	}
	for kind, extra := range map[string]string{
		"VEVENT": "DTSTART:20260110T100000Z", "VTODO": "STATUS:NEEDS-ACTION", "VJOURNAL": `DESCRIPTION:a\nnote`,
	} {
		cal, err := ical.NewDecoder(strings.NewReader(item(kind, kind, "SUMMARY:hello", extra))).Decode()
		if err != nil {
			t.Fatal(err)
		}
		o, err := c.PutCalendarObject(ctx, cals[0].Path+kind+".ics", cal, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.GetCalendarObject(ctx, o.Path)
		if err != nil || got.ETag != o.ETag || got.Data.Children[0].Props.Get("SUMMARY").Value != "hello" {
			t.Fatalf("%+v %v", got, err)
		}
		list, err := c.QueryCalendar(ctx, cals[0].Path, &caldav.CalendarQuery{
			CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR", AllProps: true, AllComps: true},
			CompFilter:  caldav.CompFilter{Name: "VCALENDAR", Comps: []caldav.CompFilter{{Name: kind}}},
		})
		if err != nil || len(list) != 1 || !strings.HasSuffix(list[0].Path, kind+".ics") {
			t.Fatalf("%s: %+v %v", kind, list, err)
		}
	}
}

func TestDates(t *testing.T) {
	e, ctx := start(t), context.Background()
	c, _ := caldav.NewClient(e.http, e.url)
	for name, lines := range map[string][]string{
		"in":      {"DTSTART:20260110T100000Z", "DTEND:20260110T110000Z"},
		"allday":  {"DTSTART;VALUE=DATE:20260110", "DTEND;VALUE=DATE:20260111"},
		"repeats": {"DTSTART:20200101T100000Z", "RRULE:FREQ=DAILY"},
		"oddzone": {"DTSTART;TZID=Made Up:20260110T100000"},
		"old":     {"DTSTART:20250110T100000Z", "DTEND:20250110T110000Z"},
	} {
		e.want(201, "PUT", "/me/calendars/personal/"+name+".ics", item("VEVENT", name, lines...), ics...)
	}
	list, err := c.QueryCalendar(ctx, "/me/calendars/personal/", &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR", AllProps: true, AllComps: true},
		CompFilter: caldav.CompFilter{Name: "VCALENDAR", Comps: []caldav.CompFilter{{
			Name: "VEVENT", Start: time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 1, 11, 0, 0, 0, 0, time.UTC),
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range list {
		got = append(got, strings.TrimSuffix(filepath.Base(o.Path), ".ics"))
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"allday", "in", "oddzone", "repeats"}) {
		t.Errorf("got %v", got)
	}
}

func TestContactClient(t *testing.T) {
	e, ctx := start(t), context.Background()
	c, err := carddav.NewClient(e.http, e.url)
	if err != nil {
		t.Fatal(err)
	}
	who, err := c.FindCurrentUserPrincipal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home, err := c.FindAddressBookHomeSet(ctx, who)
	if err != nil {
		t.Fatal(err)
	}
	books, err := c.FindAddressBooks(ctx, home)
	if err != nil || len(books) != 1 {
		t.Fatalf("%+v %v", books, err)
	}
	const in = "BEGIN:VCARD\r\nVERSION:3.0\r\nCATEGORIES:work,friends\r\nFN:Ann\r\nN:Smith\\;Jones;Ann;;;\r\nUID:1\r\nEND:VCARD\r\n"
	e.want(201, "PUT", books[0].Path+"1.vcf", in, "Content-Type", vcard.MIMEType)
	if got := e.want(200, "GET", books[0].Path+"1.vcf", ""); got != in {
		t.Errorf("contact changed: %q", got)
	}
	two := strings.NewReplacer("FN:Ann", "FN:Bob\r\nTEL:1\r\nTEL:22", "UID:1", "UID:2").Replace(in)
	e.want(201, "PUT", books[0].Path+"2.vcf", two, "Content-Type", vcard.MIMEType)
	text := func(s string) []carddav.TextMatch { return []carddav.TextMatch{{Text: s}} }
	for _, s := range []struct {
		want    int
		test    carddav.FilterTest
		filters []carddav.PropFilter
	}{
		{2, "", nil},
		{1, "", []carddav.PropFilter{{Name: "FN", TextMatches: text("ann")}}},
		{1, "", []carddav.PropFilter{{Name: "TEL", TextMatches: text("22")}}},
		{1, "", []carddav.PropFilter{{Name: "TEL", IsNotDefined: true}}},
		{2, "", []carddav.PropFilter{{Name: "FN", TextMatches: text("ann")}, {Name: "TEL"}}},
		{0, carddav.FilterAllOf, []carddav.PropFilter{{Name: "FN", TextMatches: text("ann")}, {Name: "TEL"}}},
	} {
		list, err := c.QueryAddressBook(ctx, books[0].Path, &carddav.AddressBookQuery{
			DataRequest: carddav.AddressDataRequest{AllProp: true}, FilterTest: s.test, PropFilters: s.filters,
		})
		if err != nil || len(list) != s.want {
			t.Errorf("%+v: got %d, %v", s, len(list), err)
		}
	}
	e.want(204, "DELETE", books[0].Path+"1.vcf", "")
	e.want(404, "GET", books[0].Path+"1.vcf", "")
}

func TestStaleChangesAreRefused(t *testing.T) {
	e := start(t)
	const p = "/me/calendars/personal/1.ics"
	with := func(h ...string) []string { return append(h, ics...) }
	e.want(201, "PUT", p, item("VTODO", "1", "SUMMARY:a"), with("If-None-Match", "*")...)
	e.want(412, "PUT", p, item("VTODO", "1", "SUMMARY:b"), with("If-None-Match", "*")...)
	_, r, _ := e.store.Read("calendars/personal/1.ics")
	old := `"` + etag(r) + `"`
	e.want(201, "PUT", p, item("VTODO", "1", "SUMMARY:c"), with("If-Match", old)...)
	e.want(412, "DELETE", p, "", "If-Match", old)
	e.want(412, "PUT", p, item("VTODO", "1", "SUMMARY:d"), with("If-Match", `"`+strings.Repeat("0", 64)+`"`)...)
	if b := e.want(200, "GET", p, ""); !strings.Contains(b, "SUMMARY:c") {
		t.Errorf("got %s", b)
	}
	e.want(204, "DELETE", p, "")
	e.want(412, "PUT", p, item("VTODO", "1", "SUMMARY:d"), with("If-Match", old)...)
}

// A program that changes an older version must not undo, or lose, anything.
func TestStaleChangesAreCombined(t *testing.T) {
	e := start(t)
	const p = "/me/calendars/personal/1.ics"
	put := func(match string, lines ...string) string {
		t.Helper()
		r, _ := http.NewRequest("PUT", e.url+p, strings.NewReader(item("VJOURNAL", "1", lines...)))
		r.Header.Set("Content-Type", ics[1])
		if match != "" {
			r.Header.Set("If-Match", match)
		}
		resp, err := e.http.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 201 {
			t.Fatalf("got %s", resp.Status)
		}
		return resp.Header.Get("ETag")
	}
	has := func(aside int, want ...string) {
		t.Helper()
		b := e.want(200, "GET", p, "")
		for _, w := range want {
			if !strings.Contains(b, w) {
				t.Errorf("no %s in %s", w, b)
			}
		}
		if n := len(e.store.List(".conflicts")); n != aside {
			t.Errorf("%d kept aside, want %d", n, aside)
		}
	}
	old := put("", "SUMMARY:a", "DESCRIPTION:one")
	if old == "" || put(old, "SUMMARY:a", `DESCRIPTION:one\ntwo`) == "" {
		t.Error("no ETag for a normal change")
	}
	if got := put(old, "SUMMARY:phone", "DESCRIPTION:one", "SEQUENCE:1", "LAST-MODIFIED:20270101T000000Z"); got != "" {
		t.Errorf("the program is told %s, and would not fetch the result", got)
	}
	has(0, "SUMMARY:phone", `DESCRIPTION:one\ntwo`)
	// The same detail: the change counts, and the other stays to be found.
	put(old, "SUMMARY:other", "DESCRIPTION:one")
	has(1, "SUMMARY:other", `DESCRIPTION:one\ntwo`)
}

func TestCollections(t *testing.T) {
	e := start(t)
	e.want(201, "MKCALENDAR", "/me/calendars/tasks/", `<?xml version="1.0"?>
<C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:A="http://apple.com/ns/ical/"><D:set><D:prop>
<D:displayname>My tasks</D:displayname><A:calendar-color>#FF0000</A:calendar-color>
<C:supported-calendar-component-set><C:comp name="VTODO"/></C:supported-calendar-component-set></D:prop></D:set></C:mkcalendar>`)
	e.want(405, "MKCALENDAR", "/me/calendars/tasks/", "")
	e.want(201, "MKCOL", "/me/contacts/work/", `<D:mkcol xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav"><D:set><D:prop>
<D:resourcetype><D:collection/><C:addressbook/></D:resourcetype><D:displayname>Work</D:displayname></D:prop></D:set></D:mkcol>`)
	names := func(home string) (out []string) {
		c, _ := caldav.NewClient(e.http, e.url)
		cals, err := c.FindCalendars(context.Background(), home)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cals {
			out = append(out, c.Name+c.Color+strings.Join(c.SupportedComponentSet, "+"))
		}
		slices.Sort(out)
		return
	}
	if got := names("/me/calendars/"); !slices.Equal(got, []string{"My tasks#FF0000VTODO", "Personal#3f51b5VEVENT+VTODO+VJOURNAL"}) {
		t.Errorf("got %q", got)
	}
	b := e.want(207, "PROPPATCH", "/me/calendars/tasks/", `<D:propertyupdate xmlns:D="DAV:"><D:set><D:prop>
<D:displayname>Jobs &amp; more</D:displayname><X xmlns="made-up">1</X></D:prop></D:set></D:propertyupdate>`)
	if !strings.Contains(b, "200 OK") || !strings.Contains(b, "403 Forbidden") {
		t.Errorf("got %s", b)
	}
	if got := names("/me/calendars/"); got[0] != "Jobs & more#FF0000VTODO" {
		t.Errorf("got %q", got)
	}
	if code, _ := e.do("PUT", "/me/calendars/tasks/1.ics", item("VEVENT", "1", "DTSTART:20260110T100000Z"), ics...); code != 409 {
		t.Errorf("an event in a list of tasks: got %d", code)
	}
	e.want(201, "PUT", "/me/calendars/tasks/1.ics", item("VTODO", "1"), ics...)
	e.want(204, "DELETE", "/me/calendars/tasks/", "")
	e.want(404, "PROPFIND", "/me/calendars/tasks/", `<propfind xmlns="DAV:"><allprop/></propfind>`, "Depth", "0", "Content-Type", "text/xml")
	for _, r := range e.store.List("calendars") {
		if strings.HasPrefix(r.Path, "calendars/tasks/") {
			t.Errorf("left %s", r.Path)
		}
	}
}

func TestNamesAndAccess(t *testing.T) {
	e := start(t)
	resp, err := http.Get(e.url + "/me/")
	if err != nil || resp.StatusCode != 401 {
		t.Fatalf("no password: %v %v", resp.StatusCode, err)
	}
	const odd = "/me/calendars/personal/a%3Ab%25%20c%C3%A9%2A.ics"
	e.want(201, "PUT", odd, item("VTODO", "1", "SUMMARY:odd"), ics...)
	if b := e.want(200, "GET", odd, ""); !strings.Contains(b, "SUMMARY:odd") {
		t.Error(b)
	}
	if _, _, err := e.store.Read("calendars/personal/a%3Ab%25 cé%2A.ics"); err != nil {
		t.Error(err)
	}
	for _, p := range []string{
		"/me/calendars/personal/..%2F..%2Fx.ics", "/me/calendars/personal/.hidden.ics", "/me/calendars/personal/displayname",
		"/me/calendars/personal/x.vcf", "/me/calendars/personal/deep/x.ics", "/me/calendars/..%2f.sync/x.ics", "/me/calendars/none/x.ics",
	} {
		if code, _ := e.do("PUT", p, item("VTODO", "1"), ics...); code < 400 || code >= 500 {
			t.Errorf("PUT %s: got %d", p, code)
		}
	}
	if n := len(e.store.List("calendars")); n != 1 {
		t.Errorf("%d files", n)
	}
	// One damaged file must not hide the others.
	os.WriteFile(filepath.Join(e.store.Folder(), "calendars/personal/bad.ics"), []byte("junk"), 0o600)
	e.store.Scan(context.Background())
	c, _ := caldav.NewClient(e.http, e.url)
	list, err := c.QueryCalendar(context.Background(), "/me/calendars/personal/", &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR", AllProps: true, AllComps: true},
		CompFilter:  caldav.CompFilter{Name: "VCALENDAR"}})
	if err != nil || len(list) != 1 {
		t.Errorf("%v %v", list, err)
	}
	if !bytes.Contains([]byte(e.want(207, "PROPFIND", "/me/calendars/personal/", `<propfind xmlns="DAV:"><prop><getetag/></prop></propfind>`,
		"Depth", "1", "Content-Type", "text/xml")), []byte("getetag")) {
		t.Error("no etags listed")
	}
}

// Without a body, a PROPFIND asks for everything.
func TestPropfindWithoutBody(t *testing.T) {
	e := start(t)
	e.want(201, "PUT", "/me/calendars/personal/x.ics", item("VEVENT", "x", "DTSTART:20260110T100000Z"), ics...)
	for _, p := range []string{"/me/", "/me/calendars/", "/me/calendars/personal/", "/me/contacts/", "/me/contacts/personal/"} {
		if b := e.want(207, "PROPFIND", p, "", "Depth", "1"); !strings.Contains(b, "resourcetype") {
			t.Errorf("%s: %s", p, b)
		}
	}
	if b := e.want(207, "PROPFIND", "/me/calendars/personal/", "", "Depth", "1"); !strings.Contains(b, "x.ics") {
		t.Error(b)
	}
}

func TestLongName(t *testing.T) {
	e := start(t)
	p := "/me/calendars/personal/" + strings.Repeat("a", 251) + ".ics"
	e.want(201, "PUT", p, item("VEVENT", "1", "DTSTART:20260101T100000Z"), ics...)
	e.want(200, "GET", p, "")
	p = strings.Replace(p, "aaa", "aaaa", 1)
	for _, m := range []string{"PUT", "GET", "DELETE"} {
		e.want(414, m, p, item("VEVENT", "2", "DTSTART:20260101T100000Z"), ics...)
	}
}
