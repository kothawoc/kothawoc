package app

import (
	"slices"
	"strings"
	"testing"

	"personalsync/group"
)

const doctor = "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:secret-uid\r\nFN:Dr. Zo\u00eb_Z\r\nN:Z;Zo\u00eb;;Dr.;\r\nTEL;TYPE=work:+44 20 7946 0000\r\nEMAIL:zoe@example.org\r\n" +
	"ADR:;;1 High Street;Town;;;\r\nPHOTO:https://example.org/spy.png\r\nPHOTO:data:image/png;base64,AAAA\r\nNOTE:expensive\r\nX-OTHER:private\r\nKEY:data:x\r\nCATEGORIES:avoid\r\nEND:VCARD\r\n"

func TestSendContact(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	content := strings.Replace(doctor, "KEY:", group.PersonField+":"+ben.me().String()+"\r\nKEY:", 1)
	content = strings.Replace(content, ben.me().String(), somebody(t, "Cleo").me().String(), 1) // not one that ben knows
	_, err := anna.files.Write("contacts/personal/doctor.vcf", []byte(content), nil)
	ok(t, err)
	if l := anna.findCards("nobody"); len(l) > 0 {
		t.Error(l)
	}
	l := anna.findCards("zo\u00eb dr")
	if len(l) != 1 || l[0].ID != "contacts/personal/doctor.vcf" || !slices.Equal(l[0].Lines, []string{"Telephone: +44 20 7946 0000", "Mail: zoe@example.org", "Address: 1 High Street, Town", "Picture: is in it"}) {
		t.Fatalf("%+v", l)
	}
	if err := anna.sayCard(ben.me(), "accounts/x"); err == nil {
		t.Error("something else was sent")
	}
	_, err = anna.Call(Request{Do: "talk.contact", ID: ben.me().String(), Key: l[0].ID})
	ok(t, err)
	until(t, "arrived", func() bool { return len(ben.messages(anna.me())) == 1 })
	m := ben.messages(anna.me())[0]
	if m.Contact == nil || m.Contact.Name != "Dr. Zo\u00eb_Z" || m.Contact.Kept || len(m.Contact.Lines) != 4 || !strings.HasPrefix(m.Text, "Contact: Dr. Zo\u00eb_Z\nTelephone") {
		t.Fatalf("%+v", m)
	}
	if len(ben.findCards("zo\u00eb")) > 0 {
		t.Error("kept without being asked")
	}
	for range 2 {
		_, err = ben.Call(Request{Do: "talk.keep", ID: anna.me().String(), Key: m.Key})
		ok(t, err)
	}
	l = ben.findCards("zo\u00eb")
	if len(l) != 1 || !ben.messages(anna.me())[0].Contact.Kept {
		t.Fatal(l)
	}
	b, _, err := ben.files.Read(l[0].ID)
	ok(t, err)
	got := string(b)
	for _, s := range []string{"secret", "expensive", "private", "avoid", "KEY", "example.org/spy", group.PersonField} {
		if strings.Contains(got, s) {
			t.Error("sent as well: ", s)
		}
	}
	for _, s := range []string{"TYPE=work", "N:Z;Zo\u00eb;;Dr.;", "data:image/png", "UID:card-"} {
		if !strings.Contains(got, s) {
			t.Error("missing: ", s, got)
		}
	}
	// What a friend sends is not trusted to be as this app makes it.
	c, i, err := cardToSend([]byte(content))
	if err != nil || c.Value(group.PersonField) != "" || len(i.Lines) != 4 {
		t.Error(err, c, i)
	}
	anna.say(ben.me(), "just text")
	until(t, "text", func() bool { return len(ben.messages(anna.me())) == 2 })
	if err := ben.keepContact(anna.me(), ben.messages(anna.me())[1].Key); err == nil {
		t.Error("kept nothing")
	}
}
