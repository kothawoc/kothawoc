package dav

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"personalsync/identity"
	"personalsync/pim"
	"personalsync/store"
)

func TestManage(t *testing.T) {
	f, err := store.Open(t.TempDir(), identity.ID{1}, store.Options{Merge: pim.Merger{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	names := func(kind string) string {
		l, err := Collections(f, kind)
		must(err)
		out := ""
		for _, c := range l {
			out += c.ID + "=" + c.Name + c.Color + ";"
		}
		return out
	}
	if got := names(Calendars); got != "calendars/personal=Personal;" {
		t.Error(got)
	}
	id, err := Create(f, Calendars, " Fam\u00edlia  & co ", "#ff0000")
	must(err)
	if got := names(Calendars); got != "calendars/fam\u00edlia-co=Fam\u00edlia & co#ff0000;calendars/personal=Personal;" {
		t.Error(got)
	}
	for _, bad := range [][3]string{{"mail", "x", ""}, {Calendars, " ", ""}, {Calendars, "x", "red"}, {Contacts, "x", "#ff0000"}, {Calendars, "personal", ""}} {
		if _, err := Create(f, bad[0], bad[1], bad[2]); err == nil {
			t.Error("made", bad)
		}
	}
	// Another name with the same folder.
	second, err := Create(f, Calendars, "fam\u00edlia co!", "")
	must(err)
	if second != id+"-2" {
		t.Error(second)
	}
	must(Delete(f, second))
	must(Change(f, id, "Family", ""))
	if got := names(Calendars); got != id+"=Family#ff0000;calendars/personal=Personal;" {
		t.Error(got)
	}
	_, err = f.Write(id+"/x.ics", []byte("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n"), nil)
	must(err)
	if l, _ := Collections(f, Calendars); l[0].Items != 1 {
		t.Error(l)
	}
	must(Delete(f, id))
	for _, bad := range []string{id, "mail/main", "calendars", "calendars/..", "", "calendars/personal/x"} {
		if Delete(f, bad) == nil || Change(f, bad, "x", "") == nil {
			t.Error("changed", bad)
		}
	}
	// The one that is only offered can be renamed, which makes it real.
	must(Change(f, "contacts/personal", "Friends", ""))
	if got := names(Contacts); got != "contacts/personal=Friends;" {
		t.Error(got)
	}
}

// Another program, or another device, can delete a file while the collection is deleted.
func TestDeleteWithMissingFile(t *testing.T) {
	e := start(t)
	const dir = "/me/calendars/personal/"
	for _, n := range []string{"a", "b", "c"} {
		e.want(http.StatusCreated, "PUT", dir+n+".ics", item("VEVENT", n, "DTSTART:20260110T100000Z"), ics...)
	}
	if err := os.Remove(filepath.Join(e.store.Folder(), "calendars", "personal", "a.ics")); err != nil {
		t.Fatal(err)
	}
	e.want(http.StatusNoContent, "DELETE", dir, "")
	if l := e.store.List("calendars"); len(l) != 0 {
		t.Errorf("%d files are left", len(l))
	}
}
