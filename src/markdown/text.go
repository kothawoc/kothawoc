package markdown

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// Text returns the text as one would write it without Markdown: no marks around
// words, but with lists, quotes and the addresses of links. It is empty if there
// is nothing to format.
func Text(s string) string {
	src, ok := prepare(s)
	if !ok {
		return ""
	}
	w := &writer{src: src}
	doc := reader.Parser().Parse(text.NewReader(src))
	if w.children(doc, 0); !w.formatted {
		return ""
	}
	return strings.TrimSpace(w.blocks(doc, 0, "\n\n")) + "\n"
}

// blocks has what is in n, with something between.
func (w *writer) blocks(n ast.Node, depth int, between string) string {
	var l []string
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if s := w.block(c, depth); s != "" {
			l = append(l, s)
		}
	}
	return strings.Join(l, between)
}

func indent(s, first, rest string) string {
	l := strings.Split(s, "\n")
	for i := range l {
		switch {
		case i == 0:
			l[i] = first + l[i]
		case l[i] != "" || strings.TrimSpace(rest) != "":
			l[i] = rest + l[i]
		}
		l[i] = strings.TrimRight(l[i], " ")
	}
	return strings.Join(l, "\n")
}

func (w *writer) block(n ast.Node, depth int) string {
	if depth > deepest {
		x := &writer{src: w.src}
		x.raw(n)
		return strings.TrimRight(x.plain.String(), "\n")
	}
	switch n := n.(type) {
	case *ast.Heading:
		s := w.inline(n)
		if n.Level > 2 || s == "" || strings.Contains(s, "\n") {
			return s
		}
		return s + "\n" + strings.Repeat(map[int]string{1: "=", 2: "-"}[n.Level], min(utf8.RuneCountInString(s), 70))
	case *ast.ThematicBreak:
		return strings.Repeat("-", 40)
	case *ast.Blockquote:
		return indent(w.blocks(n, depth+1, "\n\n"), "> ", "> ")
	case *ast.CodeBlock, *ast.FencedCodeBlock:
		var b strings.Builder
		for i := range n.Lines().Len() {
			l := n.Lines().At(i)
			b.Write(l.Value(w.src))
		}
		return indent(printable(strings.TrimRight(b.String(), "\n")), "    ", "    ")
	case *ast.List:
		var l []string
		num := min(max(n.Start, 0), 1_000_000)
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			mark := "- "
			if n.IsOrdered() {
				mark = fmt.Sprintf("%d. ", num)
				num++
			}
			between := "\n\n"
			if n.IsTight {
				between = "\n"
			}
			l = append(l, indent(w.blocks(c, depth+1, between), mark, strings.Repeat(" ", len(mark))))
		}
		if n.IsTight {
			return strings.Join(l, "\n")
		}
		return strings.Join(l, "\n\n")
	case *east.Table:
		var rows []string
		for r := n.FirstChild(); r != nil; r = r.NextSibling() {
			var cells []string
			for c := r.FirstChild(); c != nil; c = c.NextSibling() {
				cells = append(cells, w.inline(c))
			}
			rows = append(rows, strings.Join(cells, " | "))
		}
		return strings.Join(rows, "\n")
	}
	return w.inline(n)
}

// inline is the text of a paragraph.
func (w *writer) inline(n ast.Node) string {
	var b strings.Builder
	w.words(&b, n, 0)
	return strings.TrimRight(b.String(), "\n")
}

func (w *writer) words(b *strings.Builder, n ast.Node, depth int) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			if n.Kind() == ast.KindCodeSpan {
				b.WriteString(printable(strings.ReplaceAll(string(c.Segment.Value(w.src)), "\n", " ")))
				continue
			}
			b.WriteString(printable(string(unescape(c.Segment.Value(w.src)))))
			if c.SoftLineBreak() || c.HardLineBreak() {
				b.WriteString("\n")
			}
		case *ast.String:
			b.WriteString(printable(string(c.Value)))
		case *ast.AutoLink:
			b.WriteString(printable(string(c.Label(w.src))))
		case *ast.Link:
			w.linked(b, c, string(c.Destination), depth)
		case *ast.Image:
			w.linked(b, c, string(c.Destination), depth)
		case *east.TaskCheckBox:
			if c.IsChecked {
				b.WriteString("[x] ")
			} else {
				b.WriteString("[ ] ")
			}
		default:
			if depth < 50 {
				w.words(b, c, depth+1)
			}
		}
	}
}

func (w *writer) linked(b *strings.Builder, n ast.Node, to string, depth int) {
	var label strings.Builder
	if depth < 50 {
		w.words(&label, n, depth+1)
	}
	to = printable(string(unescape([]byte(to))))
	switch s := label.String(); {
	case strings.TrimSpace(s) == "":
		b.WriteString(to)
	case s == to || "mailto:"+s == to:
		b.WriteString(s)
	default:
		b.WriteString(s + " (" + to + ")")
	}
}
