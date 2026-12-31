package ldap

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/glauth/ldap"
)

func (e *env) read(p string) string {
	e.Helper()
	b, _, err := e.store.Read("contacts/" + p)
	if err != nil {
		e.Fatal(err)
	}
	return string(b)
}

func attr(name string, values ...string) ldap.PartialAttribute {
	return ldap.PartialAttribute{AttrType: name, AttrVals: values}
}

func TestModify(t *testing.T) {
	e := start(t)
	s := &Server{Store: e.store}
	const dn = `uid=zoe\,1,ou=personal,` + Base
	do := func(want ldap.LDAPResultCode, f func(r *ldap.ModifyRequest)) {
		t.Helper()
		r := ldap.NewModifyRequest(dn)
		f(r)
		if got, err := s.Modify(User, *r, nil); got != want || err != nil {
			t.Errorf("got %d, %v, want %d", got, err, want)
		}
	}
	lines := func(want string) {
		t.Helper()
		got := map[string]int{}
		for _, l := range strings.Split(e.read("personal/zoe,1.vcf"), "\r\n") {
			got[l]++
		}
		for _, l := range strings.Split(want, "\r\n") {
			if got[l]--; got[l] < 0 {
				t.Errorf("no line %q in\n%s", l, e.read("personal/zoe,1.vcf"))
			}
		}
		for l, n := range got {
			if n > 0 {
				t.Errorf("unexpected line %q", l)
			}
		}
	}
	lines(ann)

	// Nothing but what was asked for changes.
	do(0, func(r *ldap.ModifyRequest) {
		r.Replace("mobile", []string{"+44 7700 900 999"})
		r.Replace("sn", []string{"Smith; Brown"})
		r.Delete("description", nil)
		r.Add("mail", []string{"third@example.org"})
		r.Delete("mail", []string{"second@example.org"})
		r.Replace("mozillaHomeLocalityName", []string{"Village, North"})
		r.Replace("objectClass", []string{"top", "person"})
	})
	after := strings.NewReplacer("+44 7700-900 123", "+44 7700 900 999", `Smith\;Jones`, `Smith\; Brown`,
		"NOTE:two\\nlines\r\n", "", "EMAIL:second@", "EMAIL:third@", ";Town;", `;Village\, North;`).Replace(ann)
	lines(after)
	c, err := e.dial(User, "secret")
	if err != nil {
		t.Fatal(err)
	}
	if n, l, err := e.find(c, dn, 0, 0, "(objectClass=*)", "sn", "mobile", "mail"); err != nil || len(n) != 1 ||
		l[0].GetAttributeValue("sn") != "Smith; Brown" || strings.Join(l[0].GetAttributeValues("mail"), " ") != "zoe@example.org third@example.org" {
		t.Error(n, err)
	}

	// Refused as a whole.
	for _, x := range []struct {
		code ldap.LDAPResultCode
		bad  ldap.PartialAttribute
	}{
		{ldap.LDAPResultUndefinedAttributeType, attr("shoeSize", "9")}, {ldap.LDAPResultObjectClassViolation, attr("cn")},
		{ldap.LDAPResultNotAllowedOnRDN, attr("uid", "other")}, {ldap.LDAPResultConstraintViolation, attr("title", "a", "b")},
		{ldap.LDAPResultConstraintViolation, attr("sn", `a\`)},
	} {
		do(x.code, func(r *ldap.ModifyRequest) { r.Replace("o", []string{"X"}); r.Replace(x.bad.AttrType, x.bad.AttrVals) })
	}
	do(ldap.LDAPResultNoSuchAttribute, func(r *ldap.ModifyRequest) { r.Delete("mail", []string{"nobody@example.org"}) })
	lines(after)

	r := ldap.NewModifyRequest(dn)
	r.Replace("sn", []string{"x"})
	if got, _ := s.Modify("", *r, nil); got != ldap.LDAPResultInsufficientAccessRights {
		t.Error("changed without a password", got)
	}
	r.Dn = "ou=personal," + Base
	if got, _ := s.Modify(User, *r, nil); got != ldap.LDAPResultUnwillingToPerform {
		t.Error(got)
	}
	r.Dn = "uid=group,ou=work," + Base
	if got, _ := s.Modify(User, *r, nil); got != ldap.LDAPResultNoSuchObject {
		t.Error("changed a list", got)
	}

	// A uri stays one, and a field that gets empty goes.
	r = ldap.NewModifyRequest("uid=bob,ou=personal," + Base)
	r.Replace("telephoneNumber", []string{"+2 3"})
	r.Replace("displayName", []string{"Robert"})
	r.Replace("street", []string{"New St 1"})
	r.Replace("fax", []string{"5"})
	if got, err := s.Modify(User, *r, nil); got != 0 || err != nil {
		t.Fatal(got, err)
	}
	r = ldap.NewModifyRequest("uid=bob,ou=personal," + Base)
	r.Replace("street", nil)
	if got, err := s.Modify(User, *r, nil); got != 0 || err != nil {
		t.Fatal(got, err)
	}
	if b := e.read("personal/bob.vcf"); !strings.Contains(b, "TEL;VALUE=uri:tel:+2-3\r\n") || !strings.Contains(b, "FN:Robert\r\n") ||
		!strings.Contains(b, "TEL;TYPE=FAX:5\r\n") || strings.Contains(b, "ADR") {
		t.Error(b)
	}
}

func TestAdd(t *testing.T) {
	e := start(t)
	s := &Server{Store: e.store}
	person := []ldap.PartialAttribute{
		attr("objectClass", "top", "inetOrgPerson"), attr("cn", "Dan Dare"), attr("sn", "Dare"), attr("givenName", "Dan"),
		attr("mail", "dan@example.org", "d@example.net"), attr("homePhone", "1"), attr("mobile", "2"), attr("telephoneNumber", "3"),
		attr("street", "Low St; 2"), attr("l", "City"), attr("mozillaHomeStreet", "High St"), attr("o", "Eagle"), attr("ou", "Space"),
		attr("description", "line 1\nline 2"), attr("title", "Pilot"),
	}
	add := func(want ldap.LDAPResultCode, dn string, attrs ...ldap.PartialAttribute) {
		t.Helper()
		if got, err := s.Add(User, ldap.NewAddRequest(dn, attrs...), nil); got != want || err != nil {
			t.Errorf("%s: got %d, %v, want %d", dn, got, err, want)
		}
	}
	add(0, "cn=Dan Dare,ou=work,"+Base, person...)
	add(ldap.LDAPResultEntryAlreadyExists, "cn=dan dare,ou=work,"+Base, person...)
	add(ldap.LDAPResultEntryAlreadyExists, "uid=carol,ou=work,"+Base, person...)
	add(ldap.LDAPResultNoSuchObject, "uid=x,ou=other,"+Base, person...)
	add(ldap.LDAPResultNoSuchObject, "uid=x,uid=carol,ou=work,"+Base, person...)
	for _, bad := range []string{"uid=../x", "uid=.x", "uid=a/b", "uid=", "ou=new", `uid=a\00b`, `uid=a\0d\0ab`} {
		add(ldap.LDAPResultNamingViolation, bad+",ou=work,"+Base, person...)
	}
	add(ldap.LDAPResultNamingViolation, "uid=a,ou=work,"+Base, attr("uid", "b"), attr("cn", "x"))
	add(ldap.LDAPResultUndefinedAttributeType, "uid=y,ou=work,"+Base, attr("cn", "Y"), attr("shoeSize", "9"))
	if got, _ := s.Add("", ldap.NewAddRequest("uid=z,ou=work,"+Base, person...), nil); got != ldap.LDAPResultInsufficientAccessRights {
		t.Error("added without a password")
	}
	if l := e.store.List("contacts/work"); len(l) != 5 {
		t.Errorf("%d files", len(l))
	}

	c, err := e.dial(User, "secret")
	if err != nil {
		t.Fatal(err)
	}
	n, l, err := e.find(c, "cn=Dan Dare,ou=work,"+Base, 0, 0, "(objectClass=*)")
	if err != nil || len(n) != 1 {
		t.Fatal(n, err)
	}
	for _, a := range person[1:] {
		if got := strings.Join(l[0].GetAttributeValues(a.AttrType), "|"); got != strings.Join(a.AttrVals, "|") {
			t.Errorf("%s is %q\n%s", a.AttrType, got, e.read("work/Dan Dare.vcf"))
		}
	}
}

// LDAP_SERVE keeps a server running, to try real programs with.
func TestServe(t *testing.T) {
	f := os.Getenv("LDAP_SERVE")
	if f == "" {
		t.Skip()
	}
	e := start(t)
	os.WriteFile(f, []byte(e.addr), 0o600)
	for {
		time.Sleep(50 * time.Millisecond)
		if _, err := os.Stat(f); err != nil {
			return
		}
	}
}
