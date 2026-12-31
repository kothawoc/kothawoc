package ldap

import (
	"net"
	"strings"
	"testing"

	"github.com/emersion/go-vcard"
	"github.com/glauth/ldap"
	ber "github.com/go-asn1-ber/asn1-ber"

	"personalsync/pim"
)

// raw is a program that speaks the protocol, as the library's client cannot rename.
type raw struct {
	*testing.T
	c  net.Conn
	id int64
}

func (r *raw) ask(op *ber.Packet) int64 {
	r.Helper()
	r.id++
	p := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
	p.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, r.id, ""))
	p.AppendChild(op)
	if _, err := r.c.Write(p.Bytes()); err != nil {
		r.Fatal(err)
	}
	a, err := ber.ReadPacket(r.c)
	if err != nil {
		r.Fatal(err)
	}
	return a.Children[1].Children[0].Value.(int64)
}

func text(s string) *ber.Packet {
	return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, s, "")
}

func (r *raw) rename(dn, to, above string) int64 {
	r.Helper()
	op := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationModifyDNRequest, nil, "")
	op.AppendChild(text(dn))
	op.AppendChild(text(to))
	op.AppendChild(ber.NewBoolean(ber.ClassUniversal, ber.TypePrimitive, ber.TagBoolean, true, ""))
	if above != "" {
		op.AppendChild(ber.NewString(ber.ClassContext, ber.TypePrimitive, 0, above, ""))
	}
	return r.ask(op)
}

func TestRename(t *testing.T) {
	e := start(t)
	c, err := net.Dial("tcp", e.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := &raw{T: t, c: c}
	const bob = "uid=bob,ou=personal," + Base
	if got := r.rename(bob, "uid=x", ""); got == 0 {
		t.Fatal("renamed without a password")
	}
	bind := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationBindRequest, nil, "")
	bind.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, 3, ""))
	bind.AppendChild(text(User))
	bind.AppendChild(ber.NewString(ber.ClassContext, ber.TypePrimitive, 0, "secret", ""))
	if got := r.ask(bind); got != 0 {
		t.Fatal(got)
	}
	gone := func(p string) {
		t.Helper()
		if _, there := e.store.Stat("contacts/" + p); there {
			t.Error(p, "is still there")
		}
	}
	for _, x := range []struct {
		dn, to, above string
		want          int64
	}{
		{bob, "uid=robert", "", 0},
		{bob, "uid=x", "", ldap.LDAPResultNoSuchObject},
		{"uid=robert,ou=personal," + Base, "cn=Robert B", "", 0}, // the name that is shown too
		{"cn=Robert B,ou=personal," + Base, "uid=carol", "ou=work," + Base, ldap.LDAPResultEntryAlreadyExists},
		{"cn=Robert B,ou=personal," + Base, "uid=rob", "ou=work," + Base, 0},
		{"uid=rob,ou=work," + Base, "uid=rob", "ou=nowhere," + Base, ldap.LDAPResultNoSuchObject},
		{"uid=rob,ou=work," + Base, "uid=../rob", "", ldap.LDAPResultNamingViolation},
		{"uid=rob,ou=work," + Base, "mail=rob", "", ldap.LDAPResultNamingViolation},
		{"ou=work," + Base, "ou=job", "", ldap.LDAPResultUnwillingToPerform},
	} {
		if got := r.rename(x.dn, x.to, x.above); got != x.want {
			t.Errorf("%+v: %d", x, got)
		}
	}
	gone("personal/bob.vcf")
	gone("personal/robert.vcf")
	gone("personal/Robert B.vcf")
	if b := e.read("work/rob.vcf"); !strings.Contains(b, "FN:Robert B\r\n") || !strings.Contains(b, "TEL;VALUE=uri:tel:+1\r\n") {
		t.Error(b)
	}
}

func TestBooks(t *testing.T) {
	e := start(t)
	c, err := e.dial(User, "secret")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: e.store}
	add := func(dn string, attrs ...ldap.PartialAttribute) ldap.LDAPResultCode {
		t.Helper()
		got, err := s.Add(User, ldap.NewAddRequest(dn, attrs...), nil)
		if err != nil {
			t.Error(dn, err)
		}
		return got
	}
	unit := attr("objectClass", "organizationalUnit")
	if got := add("ou=My Friends,"+Base, unit); got != 0 {
		t.Fatal(got)
	}
	for _, dn := range []string{"ou=my friends," + Base, "ou=work," + Base} {
		if got := add(dn, unit); got != ldap.LDAPResultEntryAlreadyExists {
			t.Error(dn, got)
		}
	}
	for _, dn := range []string{"ou=a/b," + Base, "ou=.x," + Base, "ou=," + Base, "ou=a,ou=work," + Base} {
		if add(dn, unit) == 0 {
			t.Error("made", dn)
		}
	}
	if got := add("uid=eve,ou=My Friends,"+Base, attr("cn", "Eve")); got != 0 {
		t.Fatal(got)
	}
	if got, _ := s.Delete(User, "ou=My Friends,"+Base, nil); got != ldap.LDAPResultNotAllowedOnNonLeaf {
		t.Error("deleted with a contact in it", got)
	}
	for _, dn := range []string{"uid=eve,ou=my friends," + Base, "ou=My Friends," + Base} {
		if got, err := s.Delete(User, dn, nil); got != 0 || err != nil {
			t.Error(dn, got, err)
		}
	}
	if n, _, _ := e.find(c, Base, 2, 0, "(ou=*friends*)"); len(n) != 0 {
		t.Error(n)
	}
}

func TestPhoto(t *testing.T) {
	e := start(t)
	c, err := e.dial(User, "secret")
	if err != nil {
		t.Fatal(err)
	}
	const dn = "uid=bob,ou=personal," + Base
	jpeg := "\xff\xd8\xff\xe0 \x00\x01" + strings.Repeat("\x00\x80 pic\n", 20_000) + " "
	put := func(v ...string) error {
		r := ldap.NewModifyRequest(dn)
		r.Replace("jpegPhoto", v)
		return c.Modify(r)
	}
	get := func(attrs ...string) []string {
		t.Helper()
		_, l, err := e.find(c, dn, 0, 0, "(objectClass=*)", attrs...)
		if err != nil || len(l) != 1 {
			t.Fatal(err, len(l))
		}
		return l[0].GetAttributeValues("jpegPhoto")
	}
	if err := put(jpeg); err != nil {
		t.Fatal(err)
	}
	for _, a := range [][]string{nil, {"*"}, {"cn", "jpegphoto"}} {
		if v := get(a...); len(v) != 1 || v[0] != jpeg {
			t.Error("not the same picture for", a, len(v))
		}
	}
	if v := get("cn"); len(v) > 0 {
		t.Error("sent without being asked for")
	}
	card, err := vcard.NewDecoder(strings.NewReader(e.read("personal/bob.vcf"))).Decode()
	if err != nil || string(pim.Photo(card)) != jpeg {
		t.Error("not in the contact", err)
	}
	if put("no picture") == nil || put(jpeg, jpeg+"x") == nil {
		t.Error("taken")
	}
	r := ldap.NewModifyRequest(dn)
	r.Replace("title", []string{"Dr"})
	if err := c.Modify(r); err != nil || len(get()) != 1 {
		t.Error("lost by another change", err)
	}
	if err := put(); err != nil || len(get()) != 0 || strings.Contains(e.read("personal/bob.vcf"), "PHOTO") {
		t.Error("not removed", err)
	}
}
