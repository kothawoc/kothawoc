package ldap

import (
	"slices"
	"strings"

	"github.com/emersion/go-vcard"
)

// fromCard turns a contact into an entry. The names are those of inetOrgPerson
// and, for what that lacks, the ones Thunderbird uses.
func fromCard(dn, id string, c vcard.Card, modified int64) *entry {
	if strings.EqualFold(c.Value(vcard.FieldKind), "group") || strings.EqualFold(c.Value("X-ADDRESSBOOKSERVER-KIND"), "group") {
		return nil // a list of other contacts
	}
	e := newEntry(dn, "objectClass", "top", "objectClass", "person", "objectClass", "organizationalPerson",
		"objectClass", "inetOrgPerson", "objectClass", "mozillaAbPersonAlpha", "uid", id)

	mails := ordered(c[vcard.FieldEmail])
	org := parts(c.Get(vcard.FieldOrganization), 2)
	n := parts(c.Get(vcard.FieldName), 5) // family, given, middle, prefix, suffix
	name := first(c.PreferredValue(vcard.FieldFormattedName), strings.Join(strings.Fields(n[1]+" "+n[0]), " "), org[0])
	if name == "" && len(mails) > 0 {
		name = mails[0].Value
	}
	if name = first(name, id); true {
		e.add("cn", name)
		e.add("displayName", name)
	}
	e.add("sn", first(n[0], name)) // always required
	e.add("givenName", n[1])
	e.add("mozillaNickname", c.PreferredValue(vcard.FieldNickname))
	for i, m := range mails {
		e.add("mail", m.Value)
		if i == 1 {
			e.add("mozillaSecondEmail", m.Value)
		}
	}
	for _, t := range ordered(c[vcard.FieldTelephone]) {
		attr := phoneNames[phoneAttribute(t)]
		v := t.Value
		if len(v) > 4 && strings.EqualFold(v[:4], "tel:") {
			v = v[4:]
		}
		e.add(attr, v)
	}
	// Only the first of each kind, or the parts of two would be mixed.
	work, home := []string{"mozillaWorkStreet2", "street", "l", "st", "postalCode", "c"},
		[]string{"mozillaHomeStreet2", "mozillaHomeStreet", "mozillaHomeLocalityName", "mozillaHomeState", "mozillaHomePostalCode", "mozillaHomeCountryName"}
	var haveWork, haveHome bool
	for _, a := range ordered(c[vcard.FieldAddress]) {
		attrs, have := work, &haveWork
		if has(a, "home") {
			attrs, have = home, &haveHome
		}
		if *have {
			continue
		}
		*have = true
		p := parts(a, 7)
		if attrs[1] == "street" {
			e.add("postOfficeBox", p[0])
		}
		for i, attr := range attrs {
			e.add(attr, p[i+1])
		}
	}
	for _, u := range ordered(c[vcard.FieldURL]) {
		if has(u, "home") {
			e.add("mozillaHomeUrl", u.Value)
		} else {
			e.add("mozillaWorkUrl", u.Value)
		}
		e.add("labeledURI", u.Value)
	}
	e.add("title", c.PreferredValue(vcard.FieldTitle))
	e.add("o", org[0])
	e.add("ou", org[1])
	e.add("description", c.PreferredValue(vcard.FieldNote))
	e.add("modifyTimestamp", timestamp(modified))
	return e
}

var phoneNames = map[string]string{
	"telephonenumber": "telephoneNumber", "facsimiletelephonenumber": "facsimileTelephoneNumber", "pager": "pager",
	"mobile": "mobile", "homephone": "homePhone",
}

func phoneAttribute(t *vcard.Field) string {
	switch {
	case has(t, "fax"):
		return "facsimiletelephonenumber"
	case has(t, "pager"):
		return "pager"
	case has(t, "cell"):
		return "mobile"
	case has(t, "home"):
		return "homephone"
	}
	return "telephonenumber"
}

func first(s ...string) string {
	for _, s := range s {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

func has(f *vcard.Field, kind string) bool {
	return slices.ContainsFunc(f.Params[vcard.ParamType], func(t string) bool {
		return slices.ContainsFunc(strings.Split(t, ","), func(t string) bool { return strings.EqualFold(t, kind) })
	})
}

// ordered puts the preferred ones first.
func ordered(fields []*vcard.Field) []*vcard.Field {
	rank := func(f *vcard.Field) int {
		if has(f, "pref") || f.Params.Get(vcard.ParamPreferred) == "1" {
			return 0
		}
		return 1
	}
	out := slices.Clone(fields)
	slices.SortStableFunc(out, func(a, b *vcard.Field) int { return rank(a) - rank(b) })
	return out
}

// parts splits a value such as a name into at least n parts.
func parts(f *vcard.Field, n int) []string {
	var out []string
	if f != nil {
		start := 0
		v := f.Value
		add := func(end int) { out = append(out, strings.ReplaceAll(v[start:end], `\;`, ";")) }
		for i := range len(v) {
			if v[i] == ';' && (i == 0 || v[i-1] != '\\') {
				add(i)
				start = i + 1
			}
		}
		add(len(v))
	}
	for len(out) < n {
		out = append(out, "")
	}
	return out
}
