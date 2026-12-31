package app

import (
	"strings"
	"testing"

	"personalsync/dav"
	"personalsync/phone"
	"personalsync/profile"
)

// addressPhone has contacts of another account.
type addressPhone struct {
	fakePhone
	names []string
}

func (f *addressPhone) Open() (phone.Info, error) {
	return phone.Info{Allowed: true, Zone: "UTC", Account: "PersonalSync", Type: "personalsync.app"}, nil
}

func (f *addressPhone) Query(uri string, _ []string, where string, _ []string) (l []phone.Row, err error) {
	for _, n := range f.names {
		switch {
		case strings.HasSuffix(uri, "/raw_contacts"):
			l = append(l, phone.Row{"_id": n, "sourceid": "x" + n, "account_name": "me@example.org", "account_type": "com.example"})
		case strings.HasSuffix(uri, "/data") && strings.Contains(where, n):
			l = append(l, phone.Row{"raw_contact_id": n, "mimetype": "vnd.android.cursor.item/name", "data1": "Person " + n, "data2": n})
		}
	}
	return l, nil
}

func (f *addressPhone) Apply(_ string, ops []phone.Op) ([]string, error) {
	return make([]string, len(ops)), nil
}

func TestTakeContacts(t *testing.T) {
	p, err := profile.Open(t.TempDir())
	ok(t, err)
	f := &addressPhone{names: []string{"1", "2"}}
	a, err := Start(p, Options{Phone: f})
	ok(t, err)
	defer a.Stop()
	d := &dev{App: a, t: t}
	if _, err := d.Call(Request{Do: "phone.sources"}); err == nil {
		t.Error("it is switched off")
	}
	ok(t, d.SetFeature("phone", true))
	l := d.call(Request{Do: "phone.sources"}).([]PhoneSource)
	if len(l) != 1 || l[0].Count != 2 || l[0].Book != "me@example.org" {
		t.Fatal(l)
	}
	take := func(want int) {
		t.Helper()
		if n := d.call(Request{Do: "phone.take", Kind: l[0].Type, Name: l[0].Name}).(map[string]int)["count"]; n != want {
			t.Errorf("%d, not %d", n, want)
		}
	}
	book := func() (c dav.Collection) {
		t.Helper()
		for _, b := range d.call(Request{Do: "collections", Kind: dav.Contacts}).([]dav.Collection) {
			if b.Items > 0 {
				if c.ID != "" {
					t.Error("in two address books")
				}
				c = b
			}
		}
		return c
	}
	take(2)
	b := book()
	if b.Name != "me@example.org" || b.Items != 2 {
		t.Error(b)
	}
	d.call(Request{Do: "collection.change", ID: b.ID, Name: "Work"})
	f.names = append(f.names, "3")
	take(1)
	if b = book(); b.Name != "Work" || b.Items != 3 {
		t.Error(b)
	}
	d.call(Request{Do: "collection.remove", ID: b.ID})
	take(3) // wanted again
}
