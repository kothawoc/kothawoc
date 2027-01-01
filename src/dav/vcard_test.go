package dav

import (
	"net/http"
	"strings"
	"testing"
)

// Details that are written in an unusual way are not lost when a contact is saved.
func TestQuotedDetails(t *testing.T) {
	e := start(t)
	lines := []string{
		`N;SORT-AS="Harten","Rene":van der Harten;Rene;;;`,
		`ADR;LABEL="1 High St\, Town\nUK";TYPE=home:;;1 High St;Town;;;UK`,
		`TEL;TYPE="voice,home";VALUE=uri:tel:+44-1`,
		`EMAIL;TYPE="work",home;PREF=1:a@example.org`,
		`NOTE;X-PATH="C:\dir":here`,
	}
	const p = "/me/contacts/personal/x.vcf"
	e.want(http.StatusCreated, "PUT", p, "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:x\r\nFN:Rene\r\n"+strings.Join(lines, "\r\n")+"\r\nEND:VCARD\r\n", "Content-Type", "text/vcard")
	got := e.want(http.StatusOK, "GET", p, "")
	for _, l := range lines {
		if !strings.Contains(got, l+"\r\n") {
			t.Errorf("%s is missing in\n%s", l, got)
		}
	}
}
