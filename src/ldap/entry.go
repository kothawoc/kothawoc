package ldap

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/glauth/ldap"
	ber "github.com/go-asn1-ber/asn1-ber"
)

type entry struct {
	dn    string
	name  []string // the DN in a form that can be compared
	path  string   // the contact's file, if it is one
	book  string   // the folder, if it is an address book
	attrs []*ldap.EntryAttribute
}

func newEntry(dn string, pairs ...string) *entry {
	e := &entry{dn: dn, name: parseDN(dn)}
	for i := 0; i < len(pairs); i += 2 {
		e.add(pairs[i], pairs[i+1])
	}
	return e
}

// add adds a value, leaving out empty and repeated ones.
func (e *entry) add(name string, values ...string) {
	for _, v := range values {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		a := e.get(name)
		if a == nil {
			a = &ldap.EntryAttribute{Name: name}
			e.attrs = append(e.attrs, a)
		}
		if !slices.Contains(a.Values, v) {
			a.Values = append(a.Values, v)
		}
	}
}

func (e *entry) get(name string) *ldap.EntryAttribute {
	for _, a := range e.attrs {
		if strings.EqualFold(a.Name, name) {
			return a
		}
	}
	return nil
}

func newBook(folder string) *entry {
	e := newEntry("ou="+escapeDN(folder)+","+Base, "objectClass", "top", "objectClass", "organizationalUnit", "ou", folder)
	e.book = folder
	return e
}

// wants says whether a program asked for an attribute.
func (e *entry) wants(wanted []string, name string) bool {
	any := false
	for _, w := range wanted {
		if strings.EqualFold(w, name) || w == "*" {
			return true
		}
		any = any || w != ""
	}
	return !any
}

// Sent only when asked for by name or with "+".
func operational(name string) bool { return name == "modifyTimestamp" }

func (e *entry) pick(wanted []string) *ldap.Entry {
	wanted = slices.DeleteFunc(slices.Clone(wanted), func(s string) bool { return s == "" })
	out := &ldap.Entry{DN: e.dn}
	for _, a := range e.attrs {
		if len(wanted) == 0 && !operational(a.Name) || slices.ContainsFunc(wanted, func(w string) bool {
			return strings.EqualFold(w, a.Name) || w == "*" && !operational(a.Name) || w == "+" && operational(a.Name)
		}) {
			out.Attributes = append(out.Attributes, a)
		}
	}
	return out
}

// match does what the library's own filter does not: patterns with several
// parts, such as "a*b", and comparisons it refuses. The filter comes straight
// from the program, so its shape has to be checked.
func match(f *ber.Packet, e *entry) bool {
	any := func(test func(string) bool) bool {
		if len(f.Children) != 2 {
			return false
		}
		name, _ := f.Children[0].Value.(string)
		a := e.get(name)
		if a == nil {
			return false
		}
		return slices.ContainsFunc(a.Values, func(v string) bool { return test(fold(name, v)) })
	}
	want := func() string {
		name, _ := f.Children[0].Value.(string)
		s, _ := f.Children[1].Value.(string)
		return fold(name, s)
	}
	switch f.Tag {
	case ldap.FilterAnd:
		return !slices.ContainsFunc(f.Children, func(c *ber.Packet) bool { return !match(c, e) })
	case ldap.FilterOr:
		return slices.ContainsFunc(f.Children, func(c *ber.Packet) bool { return match(c, e) })
	case ldap.FilterNot:
		return len(f.Children) == 1 && !match(f.Children[0], e)
	case ldap.FilterPresent:
		return e.get(f.Data.String()) != nil
	case ldap.FilterEqualityMatch, ldap.FilterApproxMatch:
		return any(func(v string) bool { return v == want() })
	case ldap.FilterGreaterOrEqual:
		return any(func(v string) bool { return v >= want() })
	case ldap.FilterLessOrEqual:
		return any(func(v string) bool { return v <= want() })
	case ldap.FilterSubstrings:
		return any(func(v string) bool {
			name, _ := f.Children[0].Value.(string)
			if len(f.Children[1].Children) == 0 {
				return false
			}
			for _, part := range f.Children[1].Children {
				s, ok := fold(name, part.Data.String()), false
				switch part.Tag {
				case ldap.FilterSubstringsInitial:
					v, ok = strings.CutPrefix(v, s)
				case ldap.FilterSubstringsAny:
					_, v, ok = strings.Cut(v, s)
				case ldap.FilterSubstringsFinal:
					v, ok = strings.CutSuffix(v, s)
				}
				if !ok {
					return false
				}
			}
			return true
		})
	}
	return false
}

// fold prepares a value for comparing. Capitals never matter, and nor do
// spaces and dashes in phone numbers.
func fold(name, v string) string {
	switch strings.ToLower(name) {
	case photoKey:
		return v
	case "telephonenumber", "homephone", "mobile", "pager", "facsimiletelephonenumber":
		v = strings.NewReplacer(" ", "", "-", "").Replace(v)
	}
	return strings.ToLower(v)
}

func escapeDN(s string) string {
	var b strings.Builder
	for i := range len(s) {
		switch c := s[i]; {
		case strings.IndexByte(`,+"\<>;=#`, c) >= 0, c == ' ' && (i == 0 || i == len(s)-1):
			b.WriteString(`\` + string(rune(c)))
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\%02x`, c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// is says whether name is this entry. Programs that add a contact with "cn=" as
// its name, which here becomes its uid, look for it like that too.
func (e *entry) is(name []string) bool {
	if slices.Equal(e.name, name) {
		return true
	}
	id, ok := strings.CutPrefix(first(name...), "cn=")
	return ok && e.path != "" && e.name[0] == "uid="+id && slices.Equal(e.name[1:], name[1:])
}

func unescapeDN(s string) string {
	var out []byte
	s = strings.TrimLeft(s, " ")
	keep := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			out = append(out, s[i])
			continue
		}
		if i+2 < len(s) {
			if x, err := hex.DecodeString(s[i+1 : i+3]); err == nil {
				out, i = append(out, x[0]), i+2
				keep = len(out)
				continue
			}
		}
		i++
		out = append(out, s[i])
		keep = len(out)
	}
	return string(out[:keep]) + strings.TrimRight(string(out[keep:]), " ")
}

// parseDN splits a DN into parts such as "ou=personal" that can be compared.
func parseDN(s string) []string {
	var out []string
	var part []byte
	keep := 0 // spaces before this were escaped
	end := func() {
		p := append(part[:keep:keep], strings.TrimRight(string(part[keep:]), " ")...)
		k, v, ok := strings.Cut(string(p), "=")
		if ok {
			k = strings.TrimSpace(k) + "="
		}
		out = append(out, strings.ToLower(k+v))
		part, keep = nil, 0
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s):
			if i+2 < len(s) {
				if x, err := hex.DecodeString(s[i+1 : i+3]); err == nil {
					part, i = append(part, x[0]), i+2
					keep = len(part)
					continue
				}
			}
			i++
			part = append(part, s[i])
			keep = len(part)
		case c == ',':
			end()
		case c == ' ' && (len(part) == 0 || part[len(part)-1] == '=' && keep < len(part)):
			// not part of the name or value
		default:
			part = append(part, c)
		}
	}
	if len(part) > 0 || len(out) > 0 {
		end()
	}
	return out
}

func timestamp(ms int64) string { return time.UnixMilli(ms).UTC().Format("20060102150405Z") }
