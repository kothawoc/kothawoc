package phone

import (
	"strings"
	"testing"
)

func TestTake(t *testing.T) {
	e := start(t)
	add := func(account, typ, source string, rows ...Row) string {
		id := e.insert("raw_contacts", Row{"account_name": account, "account_type": typ, "sourceid": source})
		for _, r := range rows {
			r["raw_contact_id"] = id
			e.insert("data", r)
		}
		return id
	}
	name := func(n string) Row { return Row{"mimetype": nameKind, "data1": n, "data2": n} }
	e.insert("groups", Row{"title": "Family", "account_type": "com.google"})
	e.insert("groups", Row{"title": "My Contacts", "system_id": "Contacts", "account_type": "com.google"})
	number := Row{"mimetype": phoneKind, "data1": "+49 30 1234", "data2": "2"}
	google := Source{Type: "com.google", Name: "me@example.org"}
	ann := add(google.Name, google.Type, "g1", name("Ann"), number, Row{"mimetype": photoKind, "data15": "c21hbGw="},
		Row{"mimetype": groupKind, "data1": e.row("groups", "title", "Family")["_id"]}, Row{"mimetype": groupKind, "data1": e.row("groups", "title", "My Contacts")["_id"]})
	add(google.Name, google.Type, "g2", name("Bob"))
	add(google.Name, google.Type, "g3") // empty
	add("", "", "", name("Cat"))
	add("vnd.sec.contact.phone", "vnd.sec.contact.phone", "", name("Dan"))
	e.write("contacts/personal/eve.vcf", "BEGIN:VCARD\nVERSION:3.0\nUID:eve\nFN:Eve\nN:;Eve;;;\nEND:VCARD\n")
	e.sync() // ours do not count
	if e.photos[ann] = []byte("large"); len(e.tables["raw_contacts"]) != 6 {
		t.Fatal(e.tables["raw_contacts"])
	}
	l, err := e.s.Sources()
	google.Count = 3
	if err != nil || len(l) != 2 || l[0] != (Source{Count: 2}) || l[1] != google {
		t.Fatal(l, err)
	}
	take := func(from Source, again bool, want int) {
		t.Helper()
		if n, err := e.s.Take(from, "contacts/taken", "phone1", again); err != nil || n != want {
			t.Fatal(n, err)
		}
	}
	find := func(fn string) string {
		for _, r := range e.s.Store.List("contacts/taken") {
			if strings.Contains(e.read(r.Path), "FN:"+fn+"\n") {
				return r.Path
			}
		}
		return ""
	}
	take(google, false, 2)
	p := find("Ann")
	e.has(e.read(p), "TEL;TYPE=CELL:+49 30 1234", "CATEGORIES:Family")
	if !strings.Contains(e.read(p), "PHOTO") || !strings.Contains(e.read(p), "bGFyZ2U") {
		t.Error(e.read(p))
	}
	if r := e.row("raw_contacts", "sourceid", "g1"); r["dirty"] != "" {
		t.Error("changed at the source:", r)
	}
	take(google, false, 0)
	take(Source{}, false, 2)
	if find("Cat") == "" || find("Dan") == "" {
		t.Error("those on the phone itself")
	}
	if err := e.s.Store.Remove(p, nil); err != nil {
		t.Fatal(err)
	}
	take(google, false, 0) // deleted here since
	take(google, true, 1)
	e.sync() // and all can be shown
}
