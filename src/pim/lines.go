// Package pim merges calendar and contact files. Both formats are lists of
// content lines, inside BEGIN and END. Lines are kept exactly as written, so
// properties this program does not know are safe.
package pim

import (
	"errors"
	"fmt"
	"strings"
)

type line struct {
	group string // vCard only, such as "item1"
	name  string // in capitals
	head  string // all before the ":", with parameters
	value string // as written, still escaped
}

func (l line) text() string { return l.head + ":" + l.value }

type node struct {
	name     string // such as VEVENT
	lines    []line
	children []*node
}

func parse(b []byte) (*node, error) {
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\n ", ""), "\n\t", "") // join folded lines
	var top *node
	var stack []*node
	for raw := range strings.SplitSeq(s, "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		l, err := parseLine(raw)
		if err != nil {
			return nil, err
		}
		switch l.name {
		case "BEGIN":
			n := &node{name: strings.ToUpper(strings.TrimSpace(l.value))}
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			} else if top != nil {
				return nil, errors.New("more than one item in the file")
			} else {
				top = n
			}
			stack = append(stack, n)
		case "END":
			if len(stack) == 0 || !strings.EqualFold(strings.TrimSpace(l.value), stack[len(stack)-1].name) {
				return nil, errors.New("END without BEGIN")
			}
			stack = stack[:len(stack)-1]
		default:
			if len(stack) == 0 {
				return nil, errors.New("content outside BEGIN and END")
			}
			n := stack[len(stack)-1]
			n.lines = append(n.lines, l)
		}
	}
	if top == nil || len(stack) > 0 {
		return nil, errors.New("incomplete file")
	}
	return top, nil
}

func parseLine(raw string) (line, error) {
	quoted, end := false, -1
	for i, c := range raw {
		if c == '"' {
			quoted = !quoted
		} else if c == ':' && !quoted {
			end = i
			break
		}
	}
	if end < 0 {
		return line{}, fmt.Errorf("line without a value: %.40q", raw)
	}
	l := line{head: raw[:end], value: raw[end+1:]}
	name, _, _ := strings.Cut(l.head, ";")
	if g, n, ok := strings.Cut(name, "."); ok {
		l.group, name = g, n
	}
	l.name = strings.ToUpper(name)
	return l, nil
}

func (n *node) write(b *strings.Builder) {
	b.WriteString("BEGIN:" + n.name + "\r\n")
	for _, l := range n.lines {
		b.WriteString(l.text() + "\r\n")
	}
	for _, c := range n.children {
		c.write(b)
	}
	b.WriteString("END:" + n.name + "\r\n")
}

func (n *node) text() string {
	var b strings.Builder
	n.write(&b)
	return b.String()
}

func (n *node) get(name string) string {
	for _, l := range n.lines {
		if l.name == name {
			return l.value
		}
	}
	return ""
}

// split cuts an escaped value at each occurrence of sep that is not escaped.
// A sep of 'n' cuts at escaped line breaks instead.
func split(v string, sep byte) []string {
	var out []string
	start := 0
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			i++
			if sep == 'n' && (v[i] == 'n' || v[i] == 'N') {
				out = append(out, v[start:i-1])
				start = i + 1
			}
			continue
		}
		if sep != 'n' && v[i] == sep {
			out = append(out, v[start:i])
			start = i + 1
		}
	}
	return append(out, v[start:])
}
