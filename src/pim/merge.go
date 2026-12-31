package pim

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"
	"github.com/epiclabs-io/diff3"
)

// Merger merges .ics and .vcf files. It implements store.Merger.
type Merger struct{}

func (Merger) Handles(p string) bool {
	if strings.HasPrefix(p, ".conflicts/") {
		return false
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".ics", ".vcf":
		return true
	}
	return false
}

func (Merger) Merge(p string, base, win, lose []byte) ([]byte, bool, error) {
	if base == nil {
		return nil, false, errors.New("no shared version")
	}
	var in [3]*node
	for i, b := range [][]byte{base, win, lose} {
		n, err := parse(b)
		if err != nil {
			return nil, false, err
		}
		in[i] = n
	}
	if in[1].name != in[2].name || in[0].name != in[1].name {
		return nil, false, errors.New("different kinds of item")
	}
	if in[1].name == "VCARD" && in[1].get("VERSION") != in[2].get("VERSION") {
		return nil, false, errors.New("different vCard versions")
	}
	m := merge{exact: true, card: in[1].name == "VCARD"}
	out := []byte(m.node(in[0], in[1], in[2]).text())
	if err := Check(p, out); err != nil {
		return nil, false, fmt.Errorf("result would not be valid: %w", err)
	}
	return out, m.exact, nil
}

// Check reports whether a calendar or contact file is usable.
func Check(p string, b []byte) error {
	if _, err := parse(b); err != nil {
		return err
	}
	if strings.EqualFold(path.Ext(p), ".vcf") {
		_, err := vcard.NewDecoder(bytes.NewReader(b)).Decode()
		return err
	}
	cal, err := ical.NewDecoder(bytes.NewReader(b)).Decode()
	if err != nil {
		return err
	}
	return ical.NewEncoder(&bytes.Buffer{}).Encode(cal)
}

type merge struct {
	exact bool
	card  bool
}

// Properties that only make sense together, so they are taken from one side.
var together = map[string]string{
	"DTSTART": "#time", "DTEND": "#time", "DUE": "#time", "DURATION": "#time",
	"STATUS": "#status", "COMPLETED": "#status", "PERCENT-COMPLETE": "#status",
	"N": "#name", "FN": "#name",
}

// Properties that programs update by themselves. A clash here is not worth
// telling anyone about.
var automatic = map[string]bool{
	"DTSTAMP": true, "LAST-MODIFIED": true, "SEQUENCE": true, "PRODID": true, "REV": true,
	"VERSION": true, "CREATED": true, "X-MOZ-GENERATION": true, "X-MOZ-LASTACK": true,
}

// Properties that can appear more than once.
var several = map[string]bool{
	"ATTENDEE": true, "ATTACH": true, "CATEGORIES": true, "COMMENT": true, "CONTACT": true,
	"EXDATE": true, "RDATE": true, "RELATED-TO": true, "RESOURCES": true, "RELATED": true,
	"TEL": true, "EMAIL": true, "ADR": true, "URL": true, "IMPP": true, "LANG": true, "MEMBER": true,
	"X-SOCIALPROFILE": true,
}

func keyOf(l line) string {
	if l.group != "" {
		return "#groups" // lines share a group to show that they belong together
	}
	if k := together[l.name]; k != "" {
		return k
	}
	return l.name
}

func byKey(n *node) (order []string, m map[string][]line) {
	m = map[string][]line{}
	if n == nil {
		return
	}
	for _, l := range n.lines {
		k := keyOf(l)
		if m[k] == nil {
			order = append(order, k)
		}
		m[k] = append(m[k], l)
	}
	return
}

func texts(ls []line) []string {
	var out []string
	for _, l := range ls {
		out = append(out, l.text())
	}
	return out
}

func sameLines(a, b []line) bool {
	x, y := texts(a), texts(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// node merges two versions of one BEGIN...END block. base may be nil.
func (m *merge) node(base, win, lose *node) *node {
	out := &node{name: win.name}
	order, w := byKey(win)
	extra, l := byKey(lose)
	_, b := byKey(base)
	slices.Sort(extra)
	for _, k := range extra {
		if w[k] == nil {
			order = append(order, k)
		}
	}
	for _, k := range order {
		out.lines = append(out.lines, m.lines(k, b[k], w[k], l[k])...)
	}
	var bc []*node
	if base != nil {
		bc = base.children
	}
	out.children = m.children(bc, win.children, lose.children)
	return out
}

func (m *merge) lines(key string, base, win, lose []line) []line {
	switch {
	case sameLines(win, lose), sameLines(lose, base):
		return win
	case sameLines(win, base):
		return lose
	case key == "SEQUENCE":
		if number(lose) > number(win) {
			return lose
		}
		return win
	case automatic[key]:
		if win == nil {
			return lose
		}
		return win
	case win == nil:
		m.exact = false // removed on one side, changed on the other
		return lose
	case lose == nil:
		m.exact = false
		return win
	case key == "CATEGORIES" && len(win) == 1 && len(lose) == 1 && len(base) <= 1 && win[0].head == lose[0].head:
		var old []string
		if len(base) == 1 {
			old = split(base[0].value, ',')
		}
		out := win[0]
		out.value = strings.Join(mergeSet(old, split(win[0].value, ','), split(lose[0].value, ',')), ",")
		return []line{out}
	case several[key] && (m.card || key != "URL") || !strings.HasPrefix(key, "#") && max(len(base), len(win), len(lose)) > 1:
		return m.set(key, base, win, lose)
	case (key == "DESCRIPTION" || key == "NOTE" || key == "COMMENT") && len(base) == 1 &&
		base[0].head == win[0].head && win[0].head == lose[0].head:
		out := win[0]
		if v, ok := mergeText(base[0].value, win[0].value, lose[0].value); ok {
			out.value = v
			return []line{out}
		}
	}
	m.exact = false
	return win
}

func number(ls []line) int {
	if len(ls) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(ls[0].value))
	return n
}

// mergeSet applies what lose added and removed to win.
func mergeSet(base, win, lose []string) []string {
	var out []string
	for _, x := range win {
		if !(slices.Contains(base, x) && !slices.Contains(lose, x)) {
			out = append(out, x)
		}
	}
	for _, x := range lose {
		if !slices.Contains(base, x) && !slices.Contains(win, x) {
			out = append(out, x)
		}
	}
	return out
}

func (m *merge) set(key string, base, win, lose []line) []line {
	find := map[string]line{}
	for _, ls := range [][]line{win, lose} {
		for _, l := range ls {
			find[l.text()] = l
		}
	}
	var out []line
	old := texts(win)
	for _, x := range mergeSet(texts(base), old, texts(lose)) {
		l := find[x]
		// The same person or number with different details on each side.
		if !slices.Contains(old, x) && slices.ContainsFunc(out, func(o line) bool { return strings.EqualFold(o.value, l.value) }) {
			m.exact = false
			continue
		}
		out = append(out, l)
	}
	return out
}

// mergeText merges long text line by line.
func mergeText(base, win, lose string) (string, bool) {
	var out []string
	for _, part := range diff3.Diff3Merge(split(win, 'n'), split(base, 'n'), split(lose, 'n'), true) {
		if part.Conflict != nil {
			return "", false
		}
		out = append(out, part.Ok...)
	}
	return strings.Join(out, `\n`), true
}

func kindOf(key string) string { return strings.SplitN(key, "\n", 2)[0] }

func childKey(n *node) string {
	switch n.name {
	case "VEVENT", "VTODO", "VJOURNAL":
		return n.name + "\n" + n.get("UID") + "\n" + n.get("RECURRENCE-ID")
	case "VTIMEZONE":
		return n.name + "\n" + n.get("TZID")
	}
	return n.text() // such as alarms, which have no name of their own
}

func (m *merge) children(base, win, lose []*node) []*node {
	index := func(ns []*node) (keys []string, by map[string]*node) {
		by = map[string]*node{}
		for _, n := range ns {
			k := childKey(n)
			if by[k] == nil {
				keys = append(keys, k)
			}
			by[k] = n
		}
		return
	}
	order, w := index(win)
	extra, l := index(lose)
	_, b := index(base)
	slices.Sort(extra)
	for _, k := range extra {
		if w[k] == nil {
			order = append(order, k)
		}
	}
	var out []*node
	for _, k := range order {
		bn, wn, ln := b[k], w[k], l[k]
		switch {
		case wn != nil && ln != nil:
			switch {
			case wn.text() == ln.text(), bn != nil && ln.text() == bn.text():
				out = append(out, wn)
			case bn != nil && wn.text() == bn.text():
				out = append(out, ln)
			case wn.name == "VTIMEZONE":
				out = append(out, wn)
			default:
				out = append(out, m.node(bn, wn, ln))
			}
		case kindOf(k) == "VTIMEZONE": // may still be in use, and does no harm if not
			if wn == nil {
				wn = ln
			}
			out = append(out, wn)
		case wn != nil:
			if bn == nil || bn.text() != wn.text() { // added, or changed here and removed there
				out = append(out, wn)
			}
		default:
			if bn == nil || bn.text() != ln.text() {
				out = append(out, ln)
			}
		}
	}
	return out
}
