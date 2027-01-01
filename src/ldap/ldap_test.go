package ldap

import (
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/glauth/ldap"
	ber "github.com/go-asn1-ber/asn1-ber"

	"kothawoc/identity"
	"kothawoc/store"
)

const ann = "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:1\r\nFN:Zoë Ann (work)\r\nN:Smith\\;Jones;Zoë;;;\r\nORG:A\\, B;Sales\r\n" +
	"EMAIL:second@example.org\r\nEMAIL;TYPE=pref:zoe@example.org\r\n" +
	"TEL;TYPE=CELL:+44 7700-900 123\r\nTEL;TYPE=\"home,voice\":1\r\nTEL;TYPE=WORK,FAX:2\r\nTEL:3\r\n" +
	"ADR;TYPE=HOME:;Flat 2;1 High St;Town;;AB1;UK\r\nADR;TYPE=WORK:PO 1;;2 Low St;City;Shire;CD2;UK\r\nNOTE:two\\nlines\r\nEND:VCARD\r\n"

func card(name string) string {
	return "BEGIN:VCARD\r\nVERSION:4.0\r\nFN:" + name + "\r\nTEL;VALUE=uri:tel:+1\r\nEND:VCARD\r\n"
}

type env struct {
	*testing.T
	store *store.Store
	addr  string
}

func start(t *testing.T) *env {
	st, err := store.Open(t.TempDir(), identity.ID{1}, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { (&Server{Store: st}).Serve(ln, "secret", stop); close(done) }()
	t.Cleanup(func() { close(stop); <-done; st.Close() })
	e := &env{t, st, ln.Addr().String()}
	e.write("personal/zoe,1.vcf", ann)
	e.write("personal/bob.vcf", card("Bob"))
	e.write("work/carol.vcf", card("Carol"))
	e.write("work/group.vcf", "BEGIN:VCARD\r\nVERSION:4.0\r\nKIND:group\r\nFN:Everyone\r\nEND:VCARD\r\n")
	e.write("work/bad.vcf", "junk")
	e.write("work/displayname", "Work\n")
	return e
}

func (e *env) write(p, s string) {
	e.Helper()
	if _, err := e.store.Write("contacts/"+p, []byte(s), nil); err != nil {
		e.Fatal(err)
	}
}

func (e *env) dial(dn, pass string) (*ldap.Conn, error) {
	c, err := ldap.Dial("tcp", e.addr)
	if err != nil {
		e.Fatal(err)
	}
	e.Cleanup(c.Close)
	return c, c.Bind(dn, pass)
}

func (e *env) find(c *ldap.Conn, base string, scope, limit int, filter string, attrs ...string) ([]string, []*ldap.Entry, error) {
	r, err := c.Search(ldap.NewSearchRequest(base, scope, 0, limit, 0, false, filter, attrs, nil))
	if r == nil {
		return nil, nil, err
	}
	var names []string
	for _, x := range r.Entries {
		first, _, _ := strings.Cut(strings.ReplaceAll(x.DN, `\,`, "_"), ",")
		names = append(names, first)
	}
	return names, r.Entries, err
}

func code(err error) int {
	if e, ok := err.(*ldap.Error); ok {
		return int(e.ResultCode)
	}
	return 0
}

func TestAccess(t *testing.T) {
	e := start(t)
	for _, dn := range []string{User, "me", "cn=me", "CN=Me, DC=Kothawoc"} {
		if _, err := e.dial(dn, "secret"); err != nil {
			t.Errorf("%q: %v", dn, err)
		}
	}
	for _, x := range [][2]string{{User, "wrong"}, {User, ""}, {"", "secret"}, {"cn=other", "secret"}, {Base, "secret"}} {
		if _, err := e.dial(x[0], x[1]); err == nil {
			t.Errorf("accepted %q", x)
		}
	}
	c, err := e.dial("", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := e.find(c, "", ldap.ScopeBaseObject, 0, "(objectClass=*)"); err != nil || len(got) != 1 {
		t.Errorf("cannot see what the server is: %v %v", got, err)
	}
	if got, _, err := e.find(c, Base, ldap.ScopeWholeSubtree, 0, "(objectClass=*)"); len(got) != 0 || code(err) != int(ldap.LDAPResultInsufficientAccessRights) {
		t.Errorf("no password needed: %v %v", got, err)
	}
}

func TestDelete(t *testing.T) {
	e := start(t)
	s := &Server{Store: e.store}
	const bob = "uid=bob,ou=personal," + Base
	for _, x := range []struct {
		bound, dn string
		want      ldap.LDAPResultCode
	}{
		{"", bob, ldap.LDAPResultInsufficientAccessRights},
		{User, "ou=personal," + Base, ldap.LDAPResultNotAllowedOnNonLeaf},
		{User, "uid=nobody,ou=personal," + Base, ldap.LDAPResultNoSuchObject},
		{User, bob, ldap.LDAPResultSuccess},
		{User, bob, ldap.LDAPResultNoSuchObject},
		{User, `UID=zoe\,1, ou=personal,` + Base, ldap.LDAPResultSuccess},
	} {
		if got, err := s.Delete(x.bound, x.dn, nil); got != x.want || err != nil {
			t.Errorf("%q deleting %q: got %d, %v", x.bound, x.dn, got, err)
		}
	}
	if l := e.store.List("contacts/personal"); len(l) != 0 {
		t.Errorf("left %v", l)
	}
	if l := e.store.List("contacts/work"); len(l) != 4 {
		t.Errorf("deleted something else, left %v", l)
	}
}

func TestSearch(t *testing.T) {
	e := start(t)
	c, err := e.dial(User, "secret")
	if err != nil {
		t.Fatal(err)
	}
	const zoe, all = `uid=zoe_1`, "dc=kothawoc ou=personal uid=bob uid=zoe_1 ou=work uid=carol"
	for _, x := range []struct {
		base   string
		scope  int
		filter string
		want   string
	}{
		{Base, ldap.ScopeWholeSubtree, "(objectClass=*)", all},
		{"", ldap.ScopeWholeSubtree, "(objectClass=*)", all},
		{"DC=kothawoc", ldap.ScopeSingleLevel, "(objectClass=*)", "ou=personal ou=work"},
		{"ou=Work, dc=kothawoc", ldap.ScopeWholeSubtree, "(mail=*)", ""},
		{"ou=Work, dc=kothawoc", ldap.ScopeWholeSubtree, "(cn=*)", "uid=carol"},
		{`uid=zoe\,1,ou=personal,` + Base, ldap.ScopeBaseObject, "(objectClass=person)", zoe},
		// As Thunderbird 153 does it, which wants to search everything.
		{Base, ldap.ScopeBaseObject, "(&(objectclass=*)(|(cn=*Zo*)(mail=*Zo*)))", zoe},
		{"ou=personal," + Base, ldap.ScopeBaseObject, "(&(objectclass=*)(|(cn=*Zo*)(mail=*Zo*)))", ""},
		{`uid=zoe\2c1,ou=personal,` + Base, ldap.ScopeBaseObject, "(objectClass=person)", zoe},
		{Base, 2, "(cn=*ZOË*)", zoe},
		{Base, 2, "(mail=second@*)", zoe},
		{Base, 2, "(sn=smith;jones)", zoe},
		{Base, 2, "(mobile=*7700900*)", zoe},
		{Base, 2, "(|(cn=b*)(cn=c*))", "uid=bob uid=carol"},
		{Base, 2, "(&(cn=*)(!(cn=*o*)))", ""},
		{Base, 2, "(made-up=1)", ""},
	} {
		got, _, err := e.find(c, x.base, x.scope, 0, x.filter)
		w := strings.Fields(x.want)
		slices.Sort(got)
		slices.Sort(w)
		if err != nil || !slices.Equal(got, w) {
			t.Errorf("%q %d %s: got %v, %v", x.base, x.scope, x.filter, got, err)
		}
	}
	if _, _, err := e.find(c, "dc=other", 2, 0, "(cn=*)"); code(err) != int(ldap.LDAPResultNoSuchObject) {
		t.Errorf("unknown base: %v", err)
	}
	if got, _, err := e.find(c, Base, 2, 2, "(cn=*)"); len(got) > 2 || code(err) != int(ldap.LDAPResultSizeLimitExceeded) {
		t.Errorf("limit: %v %v", got, err)
	}

	_, es, _ := e.find(c, Base, 2, 0, "(cn=zoë*)", "*", "+")
	for attr, want := range map[string]string{
		"cn": "Zoë Ann (work)", "sn": "Smith;Jones", "givenName": "Zoë", "mail": "zoe@example.org|second@example.org",
		"mozillaSecondEmail": "second@example.org", "o": "A, B", "ou": "Sales", "mobile": "+44 7700-900 123", "homePhone": "1",
		"facsimileTelephoneNumber": "2", "telephoneNumber": "3", "mozillaHomeStreet": "1 High St", "mozillaHomeStreet2": "Flat 2",
		"street": "2 Low St", "l": "City", "postOfficeBox": "PO 1", "description": "two\nlines",
	} {
		if got := strings.Join(es[0].GetAttributeValues(attr), "|"); got != want {
			t.Errorf("%s: got %q, want %q", attr, got, want)
		}
	}
	if len(es[0].GetAttributeValues("modifyTimestamp")) != 1 {
		t.Error("no modifyTimestamp")
	}
	if _, es, _ = e.find(c, Base, 2, 0, "(cn=bob)", "telephonenumber"); len(es[0].Attributes) != 1 || es[0].GetAttributeValues("telephoneNumber")[0] != "+1" {
		t.Errorf("got %v", es[0].Attributes)
	}

	e.write("personal/bob.vcf", card("Robert"))
	if err := e.store.Remove("contacts/work/carol.vcf", nil); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := e.find(c, Base, 2, 0, "(|(cn=bob)(cn=carol)(cn=robert))"); !slices.Equal(got, []string{"uid=bob"}) {
		t.Errorf("after changes: %v", got)
	}
}

// The library's client cannot send these filters, so make them by hand.
func TestSubstrings(t *testing.T) {
	e := newEntry(Base, "cn", "Zoë Ann (work)", "mobile", "+44 7700-900 123")
	sub := func(attr string, parts ...string) *ber.Packet { // each starts with ^, * or $
		f := ber.Encode(ber.ClassContext, ber.TypeConstructed, ldap.FilterSubstrings, nil, "")
		f.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, attr, ""))
		seq := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
		for _, p := range parts {
			seq.AppendChild(ber.NewString(ber.ClassContext, ber.TypePrimitive, ber.Tag(strings.Index("^*$", p[:1])), p[1:], ""))
		}
		f.AppendChild(seq)
		return ber.DecodePacket(f.Bytes()) // as it arrives
	}
	for _, x := range []struct {
		f    *ber.Packet
		want bool
	}{
		{sub("cn", "^zoë", "$WORK)"), true},
		{sub("cn", "*zoë", "*ann", "*(w"), true},
		{sub("cn", "*ann", "*zoë"), false},
		{sub("cn", "^zoë", "$zoë ann (work)"), false},
		{sub("mobile", "*44 77", "$123"), true},
		{sub("sn", "*a"), false},
		{sub("cn"), false},
	} {
		if match(x.f, e) != x.want {
			t.Errorf("want %v for", x.want)
			ber.PrintPacket(x.f)
		}
	}
}

func TestDN(t *testing.T) {
	for _, s := range []string{"plain", " spaces ", `a,b+c"d\e<f>g;h=i#j`, "Zoë", "tab\tnew\n"} {
		if got := parseDN("uid=" + escapeDN(s) + "," + Base); len(got) != 2 || got[0] != "uid="+strings.ToLower(s) {
			t.Errorf("%q became %q", s, got)
		}
	}
	for _, s := range []string{"", `\`, ",", "=", `a\`, `\2`, " "} {
		parseDN(s) // must not panic
	}
}

func FuzzDN(f *testing.F) {
	f.Add(`uid=a\2cb, ou = x`)
	f.Fuzz(func(t *testing.T, s string) { parseDN(s) })
}
