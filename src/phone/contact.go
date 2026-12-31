package phone

import (
	"bytes"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-vcard"
)

// Kinds of rows, as Android names them.
const (
	mime       = "vnd.android.cursor.item/"
	nameKind   = mime + "name"
	phoneKind  = mime + "phone_v2"
	mailKind   = mime + "email_v2"
	postKind   = mime + "postal-address_v2"
	workKind   = mime + "organization"
	noteKind   = mime + "note"
	nickKind   = mime + "nickname"
	webKind    = mime + "website"
	dateKind   = mime + "contact_event"
	photoKind  = mime + "photo"
	labelField = "X-ABLABEL"
)

// columns has those that are understood. Android may fill in others.
var columns = map[string][]string{
	nameKind:     {"data1", "data2", "data3", "data4", "data5", "data6"},
	phoneKind:    {"data1", "data2", "data3"},
	mailKind:     {"data1", "data2", "data3"},
	postKind:     {"data2", "data3", "data4", "data5", "data6", "data7", "data8", "data9", "data10"},
	workKind:     {"data1", "data4", "data5"},
	noteKind:     {"data1"},
	nickKind:     {"data1"},
	webKind:      {"data1", "data2", "data3"},
	dateKind:     {"data1", "data2", "data3"},
	relationKind: {"data1", "data2", "data3"},
	groupKind:    {"data1"}, // its name here, not its id
}

// An item is one row of a contact, and the field it stands for.
type item struct {
	kind   string
	values Row
	field  *vcard.Field
}

// clean leaves out what is not understood, so that rows can be compared.
func clean(kind string, r Row) Row {
	out := Row{}
	for _, c := range columns[kind] {
		if v := strings.TrimSpace(r[c]); v != "" {
			out[c] = v
		}
	}
	if d := out["data2"]; kind != nameKind && d != "" && d != "0" {
		delete(out, "data3") // only custom types have a label
	}
	return out
}

func isGroup(c vcard.Card) bool {
	return strings.EqualFold(c.Value(vcard.FieldKind), "group") || strings.EqualFold(c.Value("X-ADDRESSBOOKSERVER-KIND"), "group")
}

func has(f *vcard.Field, kind string) bool {
	return slices.ContainsFunc(f.Params[vcard.ParamType], func(t string) bool {
		return slices.ContainsFunc(strings.Split(t, ","), func(t string) bool { return strings.EqualFold(t, kind) })
	})
}

// parts splits a value such as a name into at least n parts.
func parts(f *vcard.Field, n int) []string {
	var out []string
	if f != nil {
		start := 0
		for i := 0; i <= len(f.Value); i++ {
			if i == len(f.Value) || f.Value[i] == ';' && (i == 0 || f.Value[i-1] != '\\') {
				out = append(out, strings.ReplaceAll(f.Value[start:i], `\;`, ";"))
				start = i + 1
			}
		}
	}
	for len(out) < n {
		out = append(out, "")
	}
	return out
}

func join(p []string) string {
	q := make([]string, len(p))
	for i, v := range p {
		q[i] = strings.ReplaceAll(strings.TrimRight(v, `\`), ";", `\;`)
	}
	return strings.Join(q, ";")
}

// label finds a name the user made up for a phone number and the like.
func label(c vcard.Card, f *vcard.Field) *vcard.Field {
	if f.Group == "" {
		return nil
	}
	for _, l := range c[labelField] {
		if strings.EqualFold(l.Group, f.Group) {
			return l
		}
	}
	return nil
}

func setType(c vcard.Card, kind string, r Row, f *vcard.Field, known string) {
	if known != "" {
		r["data2"] = known
	} else if l := label(c, f); l != nil && l.Value != "" {
		r["data2"], r["data3"] = "0", strings.TrimSuffix(strings.TrimPrefix(l.Value, "_$!<"), ">!$_")
	} else {
		r["data2"] = others[kind]
	}
}

// Android's numbers for "other".
var others = map[string]string{phoneKind: "7", mailKind: "3", postKind: "3", webKind: "7", dateKind: "2"}

func telephone(f *vcard.Field) string {
	home, work := has(f, "home"), has(f, "work")
	switch {
	case has(f, "fax") && home:
		return "5"
	case has(f, "fax"):
		return "4"
	case has(f, "pager"):
		return "6"
	case has(f, "cell") && work:
		return "17"
	case has(f, "cell"):
		return "2"
	case home:
		return "1"
	case work:
		return "3"
	case has(f, "main"):
		return "12"
	}
	return ""
}

func homeWork(home, work string) func(*vcard.Field) string {
	return func(f *vcard.Field) string {
		switch {
		case has(f, "home"):
			return home
		case has(f, "work"):
			return work
		}
		return ""
	}
}

// What a type is in a contact, the reverse of the functions above.
var types = map[string]map[string][]string{
	phoneKind: {"1": {"HOME"}, "2": {"CELL"}, "3": {"WORK"}, "4": {"WORK", "FAX"}, "5": {"HOME", "FAX"}, "6": {"PAGER"}, "12": {"MAIN"}, "17": {"WORK", "CELL"},
		"10": {"WORK", "MAIN"}, "13": {"FAX"}, "18": {"WORK", "PAGER"}},
	mailKind: {"1": {"HOME"}, "2": {"WORK"}, "4": {"CELL"}},
	postKind: {"1": {"HOME"}, "2": {"WORK"}},
	webKind:  {"4": {"HOME"}, "5": {"WORK"}},
}

func number(v string) string {
	if len(v) > 4 && strings.EqualFold(v[:4], "tel:") {
		v, _, _ = strings.Cut(v[4:], ";")
	}
	return strings.TrimSpace(v)
}

// date gives a birthday as Android wants it, such as 1985-04-12 or --04-12.
func date(v string) string {
	v, _, _ = strings.Cut(strings.TrimSpace(v), "T")
	d := strings.ReplaceAll(strings.TrimPrefix(v, "--"), "-", "")
	if _, err := strconv.Atoi(d); err != nil {
		return ""
	}
	switch {
	case strings.HasPrefix(v, "--") && len(d) == 4:
		return "--" + d[:2] + "-" + d[2:]
	case len(d) == 8:
		return d[:4] + "-" + d[4:6] + "-" + d[6:]
	}
	return ""
}

// items turns a contact into rows.
func items(c vcard.Card) []item {
	var out []item
	add := func(kind string, f *vcard.Field, r Row) {
		if r = clean(kind, r); len(r) > 0 && (len(r) > 1 || r["data2"] == "") {
			out = append(out, item{kind, r, f})
		}
	}
	n := parts(c.Preferred(vcard.FieldName), 5) // family, given, middle, prefix, suffix
	full := c.PreferredValue(vcard.FieldFormattedName)
	if strings.TrimSpace(full) == "" {
		full = strings.Join(strings.Fields(n[3]+" "+n[1]+" "+n[2]+" "+n[0]+" "+n[4]), " ")
	}
	add(nameKind, nil, Row{"data1": full, "data2": n[1], "data3": n[0], "data4": n[3], "data5": n[2], "data6": n[4]})
	for _, f := range c[vcard.FieldTelephone] {
		r := Row{"data1": number(f.Value)}
		setType(c, phoneKind, r, f, telephone(f))
		add(phoneKind, f, r)
	}
	for _, f := range c[vcard.FieldEmail] {
		r := Row{"data1": f.Value}
		setType(c, mailKind, r, f, homeWork("1", "2")(f))
		add(mailKind, f, r)
	}
	for _, f := range c[vcard.FieldAddress] {
		p := parts(f, 7)
		r := Row{"data5": p[0], "data6": p[1], "data4": p[2], "data7": p[3], "data8": p[4], "data9": p[5], "data10": p[6]}
		setType(c, postKind, r, f, homeWork("1", "2")(f))
		add(postKind, f, r)
	}
	org := parts(c.Preferred(vcard.FieldOrganization), 2)
	add(workKind, nil, Row{"data1": org[0], "data5": org[1], "data4": c.PreferredValue(vcard.FieldTitle)})
	add(noteKind, nil, Row{"data1": c.PreferredValue(vcard.FieldNote)})
	add(nickKind, nil, Row{"data1": c.PreferredValue(vcard.FieldNickname)})
	for _, f := range c[vcard.FieldURL] {
		r := Row{"data1": f.Value}
		setType(c, webKind, r, f, homeWork("4", "5")(f))
		add(webKind, f, r)
	}
	add(dateKind, c.Get(vcard.FieldBirthday), Row{"data1": date(c.Value(vcard.FieldBirthday)), "data2": "3"})
	add(dateKind, c.Get(vcard.FieldAnniversary), Row{"data1": date(c.Value(vcard.FieldAnniversary)), "data2": "1"})
	addRelations(c, add)
	for _, g := range categories(c) {
		add(groupKind, nil, Row{"data1": g})
	}
	return out
}

// photo returns the picture, if the contact has it inside.
func photo(c vcard.Card) []byte {
	v := c.PreferredValue(vcard.FieldPhoto)
	if strings.HasPrefix(v, "data:") {
		_, v, _ = strings.Cut(v, ",")
	}
	b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(v), ""))
	if err != nil {
		return nil // likely a link
	}
	return b
}

func setPhoto(c vcard.Card, b []byte) {
	delete(c, vcard.FieldPhoto)
	if len(b) == 0 {
		return
	}
	text, png := base64.StdEncoding.EncodeToString(b), bytes.HasPrefix(b, []byte("\x89PNG"))
	if strings.HasPrefix(c.Value(vcard.FieldVersion), "4") {
		t := "image/jpeg"
		if png {
			t = "image/png"
		}
		c.Add(vcard.FieldPhoto, &vcard.Field{Value: "data:" + t + ";base64," + text})
		return
	}
	t := "JPEG"
	if png {
		t = "PNG"
	}
	c.Add(vcard.FieldPhoto, &vcard.Field{Value: text, Params: vcard.Params{"ENCODING": {"b"}, vcard.ParamType: {t}}})
}

// change makes the contact have what the rows say, where they differ from what
// it would give itself. Fields that Android does not have stay, and so do those of
// the kinds that are given to be kept.
func change(c vcard.Card, rows []item, keep ...string) {
	have := slices.DeleteFunc(items(c), func(i item) bool { return slices.Contains(keep, i.kind) })
	rows = slices.DeleteFunc(slices.Clone(rows), func(i item) bool { return slices.Contains(keep, i.kind) })
	var fresh []item
	for _, r := range rows {
		if columns[r.kind] == nil {
			continue
		}
		r.values = clean(r.kind, r.values)
		if len(r.values) == 0 || len(r.values) == 1 && r.values["data2"] != "" && r.kind != nameKind {
			continue // an empty line that was left in the editor
		}
		if i := slices.IndexFunc(have, func(h item) bool { return h.kind == r.kind && same(h.values, r.values) }); i >= 0 {
			have = slices.Delete(have, i, i+1)
		} else {
			fresh = append(fresh, r)
		}
	}
	for _, r := range fresh {
		// The most similar one is taken to be what was edited.
		best, score := -1, -1
		for i, h := range have {
			if h.kind != r.kind {
				continue
			}
			n := 0
			for _, col := range columns[r.kind] {
				if h.values[col] == r.values[col] {
					n++
				}
			}
			if n > score {
				best, score = i, n
			}
		}
		old := item{kind: r.kind, values: Row{}}
		if best >= 0 {
			old = have[best]
			have = slices.Delete(have, best, best+1)
		}
		set(c, old, r.values)
	}
	for _, h := range have {
		if h.kind != nameKind { // there is always one
			set(c, h, Row{})
		}
	}
}

func same(a, b Row) bool {
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	for k, v := range b {
		if a[k] != v {
			return false
		}
	}
	return true
}

var fieldOf = map[string]string{phoneKind: vcard.FieldTelephone, mailKind: vcard.FieldEmail, postKind: vcard.FieldAddress, webKind: vcard.FieldURL}

// set changes one item. No values means that it is removed.
func set(c vcard.Card, old item, now Row) {
	switch old.kind {
	case nameKind:
		n := parts(c.Preferred(vcard.FieldName), 5)
		n[0], n[1], n[2], n[3], n[4] = now["data3"], now["data2"], now["data5"], now["data4"], now["data6"]
		full := now["data1"]
		if full == "" {
			full = strings.Join(strings.Fields(n[3]+" "+n[1]+" "+n[2]+" "+n[0]+" "+n[4]), " ")
		}
		one(c, vcard.FieldName, join(n))
		one(c, vcard.FieldFormattedName, full)
		if full == "" {
			c.SetValue(vcard.FieldFormattedName, "") // required
		}
	case workKind:
		p := parts(c.Preferred(vcard.FieldOrganization), 2)
		p[0], p[1] = now["data1"], now["data5"]
		if strings.Join(p, "") == "" {
			p = nil
		} else if len(p) == 2 && p[1] == "" {
			p = p[:1]
		}
		one(c, vcard.FieldOrganization, join(p))
		one(c, vcard.FieldTitle, now["data4"])
	case noteKind:
		one(c, vcard.FieldNote, now["data1"])
	case nickKind:
		one(c, vcard.FieldNickname, now["data1"])
	case dateKind:
		setDate(c, old, now)
	case relationKind:
		setRelation(c, old, now)
	case groupKind:
		recategorise(c, old.values["data1"], now["data1"])
	default:
		setField(c, old, now)
	}
}

// one sets a field that is only used once.
func one(c vcard.Card, name, value string) {
	f := c.Preferred(name)
	switch {
	case value == "" && f != nil:
		remove(c, name, f)
	case value == "":
	case f == nil:
		c.AddValue(name, value)
	default:
		f.Value = value
	}
}

func remove(c vcard.Card, name string, f *vcard.Field) {
	c[name] = slices.DeleteFunc(c[name], func(g *vcard.Field) bool { return g == f })
	if len(c[name]) == 0 {
		delete(c, name)
	}
}

func setDate(c vcard.Card, old item, now Row) {
	name := map[string]string{"3": vcard.FieldBirthday, "1": vcard.FieldAnniversary}
	if from := name[old.values["data2"]]; from != "" && now["data2"] != old.values["data2"] {
		remove(c, from, old.field)
	}
	to, d := name[now["data2"]], date(now["data1"])
	if to == "" || d == "" {
		return // a contact has no other dates
	}
	if strings.HasPrefix(d, "--") {
		d = strings.Replace(d, "-", "", 3)
		d = "--" + d
	}
	c.SetValue(to, d)
}

func setField(c vcard.Card, old item, now Row) {
	name, f := fieldOf[old.kind], old.field
	if len(now) == 0 {
		if l := label(c, f); l != nil {
			remove(c, labelField, l)
		}
		remove(c, name, f)
		return
	}
	if f == nil {
		f = &vcard.Field{}
		c.Add(name, f)
	}
	switch old.kind {
	case postKind:
		p := parts(f, 7)
		p[0], p[1], p[2], p[3], p[4], p[5], p[6] = now["data5"], now["data6"], now["data4"], now["data7"], now["data8"], now["data9"], now["data10"]
		f.Value = join(p)
	case phoneKind:
		if now["data1"] != old.values["data1"] {
			if strings.HasPrefix(strings.ToLower(f.Value), "tel:") {
				f.Value = "tel:" + strings.ReplaceAll(now["data1"], " ", "-")
			} else {
				f.Value = now["data1"]
			}
		}
	default:
		f.Value = now["data1"]
	}
	if now["data2"] == old.values["data2"] && now["data3"] == old.values["data3"] {
		return
	}
	// Other types, such as PREF or VOICE, stay.
	var keep []string
	for _, t := range f.Params[vcard.ParamType] {
		for _, t := range strings.Split(t, ",") {
			if !slices.Contains([]string{"HOME", "WORK", "CELL", "FAX", "PAGER", "MAIN"}, strings.ToUpper(t)) {
				keep = append(keep, t)
			}
		}
	}
	if keep = append(keep, types[old.kind][now["data2"]]...); len(keep) > 0 {
		if f.Params == nil {
			f.Params = vcard.Params{}
		}
		f.Params[vcard.ParamType] = keep
	} else {
		delete(f.Params, vcard.ParamType)
	}
	l := label(c, f)
	switch custom := now["data3"]; {
	case custom == "" && l != nil:
		remove(c, labelField, l)
	case custom == "":
	case l != nil:
		l.Value = custom
	default:
		if f.Group == "" {
			f.Group = freeGroup(c)
		}
		c.Add(labelField, &vcard.Field{Value: custom, Group: f.Group})
	}
}

func freeGroup(c vcard.Card) string {
	used := map[string]bool{}
	for _, l := range c {
		for _, f := range l {
			used[strings.ToLower(f.Group)] = true
		}
	}
	for i := 1; ; i++ {
		if g := "item" + strconv.Itoa(i); !used[g] {
			return g
		}
	}
}

func newCard(uid string, now time.Time) vcard.Card {
	c := vcard.Card{}
	c.SetValue(vcard.FieldVersion, "3.0")
	c.SetValue(vcard.FieldUID, uid)
	c.SetValue(vcard.FieldFormattedName, "")
	c.SetValue(vcard.FieldName, ";;;;")
	c.SetValue(vcard.FieldRevision, now.UTC().Format("20060102T150405Z"))
	return c
}
