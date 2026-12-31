package phone

import (
	"strings"

	"github.com/emersion/go-vcard"
)

// Relations, such as the name of somebody's sister, are in contacts in two ways:
// RELATED with a type, from vCard 4, and Apple's field with a label, which more
// programs know. Both are read, and new ones are written in the second way.
const (
	relationKind = mime + "relation"
	relatedField = "RELATED"
	namesField   = "X-ABRELATEDNAMES"
)

// Android's numbers, and what they are called in a label. Those that Apple has
// itself get translated there.
var relations = []struct {
	number, word string
	apple        bool
}{
	{"1", "Assistant", true}, {"2", "Brother", true}, {"3", "Child", true}, {"4", "Domestic Partner", false}, {"5", "Father", true},
	{"6", "Friend", true}, {"7", "Manager", true}, {"8", "Mother", true}, {"9", "Parent", true}, {"10", "Partner", true},
	{"11", "Referred By", false}, {"12", "Relative", false}, {"13", "Sister", true}, {"14", "Spouse", true},
	{"12", "Kin", false}, // the type in RELATED
}

func addRelations(c vcard.Card, add func(kind string, f *vcard.Field, r Row)) {
	for _, name := range []string{namesField, relatedField} {
		for _, f := range c[name] {
			if name == relatedField && !strings.EqualFold(f.Params.Get(vcard.ParamValue), "text") && strings.Contains(f.Value, ":") {
				continue // the address of another contact
			}
			word := ""
			if l := label(c, f); l != nil {
				word = strings.TrimSuffix(strings.TrimPrefix(l.Value, "_$!<"), ">!$_")
			} else if t := f.Params[vcard.ParamType]; len(t) > 0 {
				word, _, _ = strings.Cut(t[0], ",")
			}
			r := Row{"data1": f.Value, "data2": "0", "data3": word}
			if strings.TrimSpace(word) == "" {
				r["data2"] = "12"
			}
			for _, k := range relations {
				if strings.EqualFold(k.word, strings.TrimSpace(word)) {
					r["data2"] = k.number
				}
			}
			add(relationKind, f, r)
		}
	}
}

func setRelation(c vcard.Card, old item, now Row) {
	f := old.field
	if len(now) == 0 {
		if l := label(c, f); l != nil {
			remove(c, labelField, l)
		}
		for _, name := range []string{namesField, relatedField} {
			if c[name] != nil {
				remove(c, name, f)
			}
		}
		return
	}
	if f == nil {
		f = &vcard.Field{}
		c.Add(namesField, f)
	}
	f.Value = now["data1"]
	if now["data2"] == old.values["data2"] && now["data3"] == old.values["data3"] {
		return
	}
	word := now["data3"]
	for _, k := range relations {
		if k.number == now["data2"] {
			if word = k.word; k.apple {
				word = "_$!<" + word + ">!$_"
			}
			break
		}
	}
	delete(f.Params, vcard.ParamType)
	l := label(c, f)
	switch {
	case word == "" && l != nil:
		remove(c, labelField, l)
	case word == "":
	case l != nil:
		l.Value = word
	default:
		if f.Group == "" {
			f.Group = freeGroup(c)
		}
		c.Add(labelField, &vcard.Field{Value: word, Group: f.Group})
	}
}
