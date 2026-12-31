package phone

import (
	"strings"
	"testing"

	"github.com/emersion/go-vcard"
)

func TestRelations(t *testing.T) {
	c, err := vcard.NewDecoder(strings.NewReader(strings.ReplaceAll(`BEGIN:VCARD
VERSION:4.0
FN:Ann
item1.X-ABRELATEDNAMES:Maria
item1.X-ABLABEL:_$!<Mother>!$_
item2.X-ABRELATEDNAMES:Rex
item2.X-ABLABEL:Dog
X-ABRELATEDNAMES:Somebody
RELATED;TYPE=spouse;VALUE=text:Bob
RELATED;TYPE=friend:urn:uuid:f81d4fae-7dec-11d0-a765-00a0c91e6bf6
END:VCARD
`, "\n", "\r\n"))).Decode()
	if err != nil {
		t.Fatal(err)
	}
	rows := func() (l []item) {
		for _, i := range items(c) {
			if i.kind == relationKind {
				l = append(l, i)
			}
		}
		return l
	}
	show := func() string {
		s := ""
		for _, i := range rows() {
			s += i.values["data1"] + " " + i.values["data2"] + i.values["data3"] + ", "
		}
		return s
	}
	if s := show(); s != "Maria 8, Rex 0Dog, Somebody 12, Bob 14, " {
		t.Fatal(s)
	}
	edit := func(f func(l []item) []item) {
		var l []item
		for _, i := range items(c) {
			l = append(l, item{kind: i.kind, values: clean(i.kind, i.values)})
		}
		change(c, f(l))
	}
	edit(func(l []item) []item {
		for _, i := range l {
			switch i.values["data1"] {
			case "Maria":
				i.values["data1"] = "Marie"
			case "Rex":
				i.values["data3"] = "Cat"
			case "Bob":
				i.values["data2"] = "10"
			}
		}
		return append(l, item{kind: relationKind, values: Row{"data1": "Tom", "data2": "2"}}, item{kind: relationKind, values: Row{"data1": "Eve", "data2": "12"}})
	})
	if s := show(); s != "Marie 8, Rex 0Cat, Somebody 12, Tom 2, Eve 12, Bob 10, " {
		t.Error(s)
	}
	if len(c[relatedField]) != 2 || c[relatedField][1].Params.Get("TYPE") != "friend" {
		t.Error("the link to another contact must stay", c[relatedField])
	}
	edit(func(l []item) (out []item) {
		for _, i := range l {
			if i.kind != relationKind || i.values["data1"] == "Tom" {
				out = append(out, i)
			}
		}
		return out
	})
	if s := show(); s != "Tom 2, " || len(c[labelField]) != 1 || len(c[relatedField]) != 1 {
		t.Error(s, c)
	}
}
