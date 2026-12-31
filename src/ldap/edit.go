package ldap

import (
	"bytes"
	"errors"
	"io/fs"
	"net"
	"path"
	"slices"
	"strings"

	"github.com/emersion/go-vcard"
	"github.com/glauth/ldap"

	"personalsync/dav"
	"personalsync/pim"
	"personalsync/store"
)

// Other names that LDAP has for the same attributes.
var aliases = map[string]string{
	"commonname": "cn", "surname": "sn", "gn": "givenname", "rfc822mailbox": "mail", "organizationname": "o",
	"organizationalunitname": "ou", "localityname": "l", "stateorprovincename": "st", "streetaddress": "street",
	"fax": "facsimiletelephonenumber", "mobiletelephonenumber": "mobile", "hometelephonenumber": "homephone",
	"pagertelephonenumber": "pager", "countryname": "c", "userid": "uid", "url": "labeleduri",
	"xmozillanickname": "mozillanickname", "xmozillasecondemail": "mozillasecondemail",
}

func attribute(name string) string {
	name, _, _ = strings.Cut(strings.ToLower(name), ";") // options such as ";lang-en"
	if a := aliases[name]; a != "" {
		return a
	}
	return name
}

const photoKey = "jpegphoto"

// change is what an entry has and shall have, by attribute.
type change map[string][]string

func (c change) set(name string, values []string) {
	var out []string
	for _, v := range values {
		if attribute(name) != photoKey {
			v = strings.TrimSpace(v)
		}
		if v != "" {
			out = append(out, v)
		}
	}
	c[attribute(name)] = out
}

// errCode is an answer other than success.
type errCode ldap.LDAPResultCode

func (e errCode) Error() string { return "refused" }

func answer(err error) (ldap.LDAPResultCode, error) {
	var code errCode
	switch {
	case err == nil:
		return ldap.LDAPResultSuccess, nil
	case errors.As(err, &code):
		return ldap.LDAPResultCode(code), nil
	case errors.Is(err, fs.ErrNotExist):
		return ldap.LDAPResultNoSuchObject, nil
	}
	return ldap.LDAPResultOperationsError, err
}

// Add makes a new contact in an address book that exists, or an address book.
func (s *Server) Add(bound string, req ldap.AddRequest, _ net.Conn) (ldap.LDAPResultCode, error) {
	if bound == "" {
		return ldap.LDAPResultInsufficientAccessRights, nil
	}
	// The name is only folded for comparing, so take the id as it was written.
	name := parseDN(req.DN())
	if len(name) < 2 {
		return ldap.LDAPResultNamingViolation, nil
	}
	key, id := firstPart(req.DN())
	if key == "ou" && len(name) == 2 && name[1] == strings.ToLower(Base) {
		return answer(s.addBook(id))
	}
	if key != "uid" && key != "cn" || !usable(id) {
		return ldap.LDAPResultNamingViolation, nil
	}
	all := s.entries()
	i := slices.IndexFunc(all, func(e *entry) bool { return e.book != "" && slices.Equal(e.name, name[1:]) })
	if i < 0 {
		return ldap.LDAPResultNoSuchObject, nil
	}
	if slices.ContainsFunc(all, func(e *entry) bool { return e.is(name) }) {
		return ldap.LDAPResultEntryAlreadyExists, nil
	}
	c := change{}
	for _, a := range req.Attributes() {
		if attribute(a.AttrType) == "uid" && (len(a.AttrVals) != 1 || a.AttrVals[0] != id) {
			if key == "uid" {
				return ldap.LDAPResultNamingViolation, nil
			}
			continue // the one from the DN is used
		}
		c.set(a.AttrType, a.AttrVals)
	}
	if key == "cn" && len(c["cn"]) == 0 {
		c["cn"] = []string{id}
	}
	card := vcard.Card{}
	card.SetValue(vcard.FieldVersion, "3.0")
	card.SetValue(vcard.FieldUID, id)
	card.SetValue(vcard.FieldFormattedName, id)
	card.SetValue(vcard.FieldName, ";;;;")
	if err := apply(card, change{}, c); err != nil {
		return answer(err)
	}
	return answer(s.save("contacts/"+all[i].book+"/"+id+".vcf", card, func(r *store.Record) error {
		if r != nil {
			return errCode(ldap.LDAPResultEntryAlreadyExists)
		}
		return nil
	}))
}

func (s *Server) addBook(folder string) error {
	if !usable(folder) || len(folder) > 100 {
		return errCode(ldap.LDAPResultNamingViolation)
	}
	if slices.ContainsFunc(s.Store.List("contacts"), func(r store.Record) bool {
		_, rest, _ := strings.Cut(r.Path, "/")
		have, _, _ := strings.Cut(rest, "/")
		return strings.EqualFold(have, folder)
	}) {
		return errCode(ldap.LDAPResultEntryAlreadyExists)
	}
	return dav.CreateIn(s.Store, "contacts/"+folder)
}

// ModifyDN gives a contact another name, or moves it to another address book.
func (s *Server) ModifyDN(bound string, req ldap.ModifyDNRequest, _ net.Conn) (ldap.LDAPResultCode, error) {
	if bound == "" {
		return ldap.LDAPResultInsufficientAccessRights, nil
	}
	all := s.entries()
	name := parseDN(req.DN())
	i := slices.IndexFunc(all, func(e *entry) bool { return e.is(name) })
	if i < 0 {
		return ldap.LDAPResultNoSuchObject, nil
	}
	if all[i].path == "" {
		return ldap.LDAPResultUnwillingToPerform, nil // the name of an address book is its folder
	}
	from := all[i].path
	key, id := firstPart(req.NewRDN())
	if key != "uid" && key != "cn" || !usable(id) || len(parseDN(req.NewRDN())) != 1 {
		return ldap.LDAPResultNamingViolation, nil
	}
	dir := path.Dir(from)
	if req.NewSuperior() != "" {
		above := parseDN(req.NewSuperior())
		j := slices.IndexFunc(all, func(e *entry) bool { return e.book != "" && slices.Equal(e.name, above) })
		if j < 0 {
			return ldap.LDAPResultNoSuchObject, nil
		}
		dir = "contacts/" + all[j].book
	}
	if dav.ReadOnly(s.Store, path.Dir(from)) {
		return ldap.LDAPResultInsufficientAccessRights, nil
	}
	to := dir + "/" + id + ".vcf"
	if slices.ContainsFunc(all, func(e *entry) bool { return e.path != "" && e.path != from && strings.EqualFold(e.path, to) }) {
		return ldap.LDAPResultEntryAlreadyExists, nil
	}
	full := ""
	if key == "cn" {
		full = id
	}
	return answer(s.rename(from, to, full))
}

// rename moves a contact's file. full, if set, is the contact's new name.
func (s *Server) rename(from, to, full string) error {
	b, rec, err := s.Store.Read(from)
	if err != nil {
		return err
	}
	card, err := vcard.NewDecoder(bytes.NewReader(b)).Decode()
	if err != nil {
		return err
	}
	if full != "" {
		one(card, vcard.FieldFormattedName, full)
	}
	same := func(r *store.Record) error {
		if r == nil || r.Hash != rec.Hash {
			return errCode(ldap.LDAPResultBusy) // changed meanwhile
		}
		return nil
	}
	if from == to {
		return s.save(to, card, same)
	}
	if err := s.save(to, card, func(r *store.Record) error {
		if r != nil {
			return errCode(ldap.LDAPResultEntryAlreadyExists)
		}
		return nil
	}); err != nil {
		return err
	}
	if err := s.Store.Remove(from, same); err != nil {
		return errors.Join(err, s.Store.Remove(to, nil))
	}
	return nil
}

// usable tells whether a file can have this name.
func usable(id string) bool {
	return id != "" && id[0] != '.' && len(id) <= 200 && !strings.ContainsAny(id, "/\\\x00\r\n")
}

// Modify changes a contact. What LDAP has no name for stays as it is.
func (s *Server) Modify(bound string, req ldap.ModifyRequest, _ net.Conn) (ldap.LDAPResultCode, error) {
	if bound == "" {
		return ldap.LDAPResultInsufficientAccessRights, nil
	}
	name := parseDN(req.Dn)
	all := s.entries()
	i := slices.IndexFunc(all, func(e *entry) bool { return e.is(name) })
	if i < 0 {
		return ldap.LDAPResultNoSuchObject, nil
	}
	if all[i].path == "" {
		return ldap.LDAPResultUnwillingToPerform, nil
	}
	return answer(s.modify(all[i].path, req))
}

var errChanged = errors.New("changed meanwhile")

func (s *Server) modify(p string, req ldap.ModifyRequest) error {
	for try := 0; ; try++ {
		b, rec, err := s.Store.Read(p)
		if err != nil {
			return err
		}
		card, err := vcard.NewDecoder(bytes.NewReader(b)).Decode()
		if err != nil {
			return err
		}
		e := fromCard("", "", card, 0)
		if e == nil {
			return errCode(ldap.LDAPResultUnwillingToPerform)
		}
		have, want := change{}, change{}
		for _, a := range e.attrs {
			have[attribute(a.Name)] = a.Values
		}
		if b := string(pim.Photo(card)); isJPEG(b) {
			have[photoKey] = []string{b}
		}
		current := func(name string) []string {
			if v, ok := want[attribute(name)]; ok {
				return v
			}
			return have[attribute(name)]
		}
		for _, a := range req.ReplaceAttributes {
			want.set(a.AttrType, a.AttrVals)
		}
		for _, a := range req.DeleteAttributes {
			v := slices.Clone(current(a.AttrType))
			for _, x := range a.AttrVals {
				j := slices.IndexFunc(v, func(y string) bool { return fold(a.AttrType, y) == fold(a.AttrType, strings.TrimSpace(x)) })
				if j < 0 {
					return errCode(ldap.LDAPResultNoSuchAttribute)
				}
				v = slices.Delete(v, j, j+1)
			}
			if len(a.AttrVals) == 0 {
				v = nil
			}
			want.set(a.AttrType, v)
		}
		for _, a := range req.AddAttributes {
			want.set(a.AttrType, append(slices.Clone(current(a.AttrType)), a.AttrVals...))
		}
		if v, ok := want["uid"]; ok {
			_, id := firstPart(req.Dn)
			if len(v) != 1 || !strings.EqualFold(v[0], id) {
				return errCode(ldap.LDAPResultNotAllowedOnRDN)
			}
		}
		if err := apply(card, have, want); err != nil {
			return err
		}
		err = s.save(p, card, func(r *store.Record) error {
			if r == nil {
				return fs.ErrNotExist
			}
			if r.Hash != rec.Hash {
				return errChanged
			}
			return nil
		})
		if !errors.Is(err, errChanged) || try == 5 {
			return err
		}
	}
}

func (s *Server) save(p string, card vcard.Card, allow func(*store.Record) error) error {
	var b bytes.Buffer
	if err := vcard.NewEncoder(&b).Encode(card); err != nil {
		return err
	}
	if err := pim.Check(p, b.Bytes()); err != nil {
		return err
	}
	if dav.ReadOnly(s.Store, path.Dir(path.Clean(p))) {
		return errCode(ldap.LDAPResultInsufficientAccessRights)
	}
	_, err := s.Store.Write(path.Clean(p), b.Bytes(), allow)
	return err
}

// firstPart returns the key and value at the start of a DN.
func firstPart(dn string) (key, value string) {
	raw := dn
	for i := 0; i < len(dn); i++ {
		if dn[i] == '\\' {
			i++
		} else if dn[i] == ',' {
			raw = dn[:i]
			break
		}
	}
	key, value, _ = strings.Cut(raw, "=")
	return attribute(strings.TrimSpace(key)), unescapeDN(value)
}

var phones = map[string]string{
	"telephonenumber": "", "homephone": "HOME", "mobile": "CELL", "pager": "PAGER", "facsimiletelephonenumber": "FAX",
}

// place is where an attribute is in a field with several parts.
type place struct {
	field, kind string // kind is the type of an address
	part, parts int
}

var places = map[string]place{
	"sn": {vcard.FieldName, "", 0, 5}, "givenname": {vcard.FieldName, "", 1, 5},
	"o": {vcard.FieldOrganization, "", 0, 1}, "ou": {vcard.FieldOrganization, "", 1, 2},
	"postofficebox": {vcard.FieldAddress, "WORK", 0, 7}, "mozillaworkstreet2": {vcard.FieldAddress, "WORK", 1, 7},
	"street": {vcard.FieldAddress, "WORK", 2, 7}, "l": {vcard.FieldAddress, "WORK", 3, 7}, "st": {vcard.FieldAddress, "WORK", 4, 7},
	"postalcode": {vcard.FieldAddress, "WORK", 5, 7}, "c": {vcard.FieldAddress, "WORK", 6, 7},
	"mozillahomestreet2": {vcard.FieldAddress, "HOME", 1, 7}, "mozillahomestreet": {vcard.FieldAddress, "HOME", 2, 7},
	"mozillahomelocalityname": {vcard.FieldAddress, "HOME", 3, 7}, "mozillahomestate": {vcard.FieldAddress, "HOME", 4, 7},
	"mozillahomepostalcode": {vcard.FieldAddress, "HOME", 5, 7}, "mozillahomecountryname": {vcard.FieldAddress, "HOME", 6, 7},
}

var texts = map[string]string{"mozillanickname": vcard.FieldNickname, "title": vcard.FieldTitle, "description": vcard.FieldNote}

// apply changes a card so that fromCard gives what is wanted.
func apply(card vcard.Card, have, want change) error {
	// Two attributes for one thing. The one that was changed counts.
	full, ok := want["cn"]
	if d, ok2 := want["displayname"]; ok2 && (!ok || slices.Equal(full, have["cn"])) {
		full, ok = d, true
	}
	if ok {
		if len(full) == 0 {
			return errCode(ldap.LDAPResultObjectClassViolation) // it must have one
		}
		one(card, vcard.FieldFormattedName, full[0])
	}
	if second, ok := want["mozillasecondemail"]; ok {
		if _, both := want["mail"]; !both {
			all := slices.DeleteFunc(slices.Clone(have["mail"]), func(v string) bool { return slices.Contains(have["mozillasecondemail"], v) })
			want["mail"] = append(all, second...)
		} else {
			for _, v := range second {
				if !slices.Contains(want["mail"], v) {
					want["mail"] = append(want["mail"], v)
				}
			}
		}
	}
	for name, values := range want {
		if slices.Equal(values, have[name]) {
			continue
		}
		pl, inPlace := places[name]
		kind, phone := phones[name]
		switch {
		case name == "cn" || name == "displayname" || name == "mozillasecondemail" || name == "uid" || name == "objectclass":
			// done, or of no meaning here
		case name == photoKey:
			if len(values) > 1 || len(values) == 1 && !isJPEG(values[0]) {
				return errCode(ldap.LDAPResultConstraintViolation)
			}
			pim.SetPhoto(card, []byte(strings.Join(values, "")))
		case name == "mail":
			several(card, vcard.FieldEmail, "", values, func(*vcard.Field) bool { return true })
		case name == "labeleduri":
			several(card, vcard.FieldURL, "", values, func(*vcard.Field) bool { return true })
		case name == "mozillahomeurl":
			several(card, vcard.FieldURL, "HOME", values, func(f *vcard.Field) bool { return has(f, "home") })
		case name == "mozillaworkurl":
			several(card, vcard.FieldURL, "WORK", values, func(f *vcard.Field) bool { return !has(f, "home") })
		case phone:
			several(card, vcard.FieldTelephone, kind, values, func(f *vcard.Field) bool { return phoneAttribute(f) == name })
		case texts[name] != "":
			if len(values) > 1 {
				return errCode(ldap.LDAPResultConstraintViolation)
			}
			one(card, texts[name], first(values...))
		case inPlace:
			if len(values) > 1 {
				return errCode(ldap.LDAPResultConstraintViolation)
			}
			v := first(values...)
			if strings.HasSuffix(v, `\`) {
				return errCode(ldap.LDAPResultConstraintViolation) // it would hide the end of the part
			}
			setPart(card, pl, v)
		default:
			return errCode(ldap.LDAPResultUndefinedAttributeType)
		}
	}
	return nil
}

// one sets a field that is only used once.
func one(card vcard.Card, name, value string) {
	f := card.Preferred(name)
	switch {
	case value == "":
		card[name] = slices.DeleteFunc(card[name], func(g *vcard.Field) bool { return g == f })
	case f == nil:
		card.AddValue(name, value)
	default:
		f.Value = value
	}
	if len(card[name]) == 0 {
		delete(card, name)
	}
}

// several sets the values of the fields that mine picks. Those that stay keep
// their type and other details, and a new value takes the place of an old one.
func several(card vcard.Card, name, kind string, values []string, mine func(*vcard.Field) bool) {
	plain := func(v string) string {
		if len(v) > 4 && strings.EqualFold(v[:4], "tel:") {
			v = v[4:]
		}
		return strings.TrimSpace(v)
	}
	values = slices.Clone(values)
	var gone []*vcard.Field
	for _, f := range card[name] {
		if !mine(f) {
			continue
		}
		if i := slices.Index(values, plain(f.Value)); i >= 0 {
			values = slices.Delete(values, i, i+1)
		} else {
			gone = append(gone, f)
		}
	}
	for _, v := range values {
		if len(gone) > 0 {
			f := gone[0]
			gone = gone[1:]
			if plain(f.Value) != strings.TrimSpace(f.Value) {
				v = "tel:" + strings.ReplaceAll(v, " ", "-")
			}
			f.Value = v
			continue
		}
		f := &vcard.Field{Value: v}
		if kind != "" {
			f.Params = vcard.Params{vcard.ParamType: {kind}}
		}
		card.Add(name, f)
	}
	card[name] = slices.DeleteFunc(card[name], func(f *vcard.Field) bool { return slices.Contains(gone, f) })
	if len(card[name]) == 0 {
		delete(card, name)
	}
}

func setPart(card vcard.Card, pl place, value string) {
	var f *vcard.Field
	for _, g := range ordered(card[pl.field]) {
		if pl.field != vcard.FieldAddress || has(g, "home") == (pl.kind == "HOME") {
			f = g
			break
		}
	}
	if f == nil {
		if value == "" {
			return
		}
		f = &vcard.Field{}
		if pl.kind != "" {
			f.Params = vcard.Params{vcard.ParamType: {pl.kind}}
		}
		card.Add(pl.field, f)
	}
	p := parts(f, pl.parts)
	p[pl.part] = value
	empty := true
	for i, v := range p {
		empty = empty && v == ""
		p[i] = strings.ReplaceAll(v, ";", `\;`)
	}
	f.Value = strings.Join(p, ";")
	if empty && pl.field != vcard.FieldName {
		card[pl.field] = slices.DeleteFunc(card[pl.field], func(g *vcard.Field) bool { return g == f })
		if len(card[pl.field]) == 0 {
			delete(card, pl.field)
		}
	}
}
