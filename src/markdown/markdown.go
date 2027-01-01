// Package markdown turns the text of posts and messages into something that Qt
// can show with formatting.
//
// The text comes from other people. So the result has only the few tags that
// are written below, never HTML from the text itself, and nothing that would be
// loaded from elsewhere: a picture would tell its owner who reads, and when.
package markdown

import (
	"bytes"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

const (
	most    = 20_000 // bytes; longer texts are shown as they are, as some take long
	deepest = 12     // lists in lists, and so on

	mostCells = 20_000 // of a table
)

// Left out are HTML, and headings that are underlined: the "-- " before a
// signature would make one of the line above.
var reader = goldmark.New(
	goldmark.WithParser(parser.NewParser(
		parser.WithBlockParsers(
			util.Prioritized(parser.NewThematicBreakParser(), 200),
			util.Prioritized(parser.NewListParser(), 300),
			util.Prioritized(parser.NewListItemParser(), 400),
			util.Prioritized(parser.NewCodeBlockParser(), 500),
			util.Prioritized(parser.NewATXHeadingParser(), 600),
			util.Prioritized(parser.NewFencedCodeBlockParser(), 700),
			util.Prioritized(parser.NewBlockquoteParser(), 800),
			util.Prioritized(parser.NewParagraphParser(), 1000),
		),
		parser.WithInlineParsers(
			util.Prioritized(parser.NewCodeSpanParser(), 100),
			util.Prioritized(parser.NewLinkParser(), 200),
			util.Prioritized(parser.NewAutoLinkParser(), 300),
			util.Prioritized(parser.NewEmphasisParser(), 500),
		),
	)),
	goldmark.WithExtensions(extension.Strikethrough, extension.Table, extension.TaskList, extension.Linkify),
)

// dashes are lines that would make a table of the line above, such as the "-- "
// before a signature.
var dashes = regexp.MustCompile(`(?m)^( {0,3})([-:][-: ]*)$`)

var deepQuote = regexp.MustCompile(`(?m)^[ >]{100}`)

var (
	mu    sync.Mutex
	known = map[string][2]string{}
)

// Render returns the text with tags, and without any formatting for a preview.
// Both are empty if there is nothing to format.
func Render(s string) (rich, plain string) {
	mu.Lock()
	defer mu.Unlock()
	if r, ok := known[s]; ok {
		return r[0], r[1]
	}
	rich, plain = render(s)
	if len(known) >= 2000 {
		clear(known)
	}
	if len(s) <= most {
		known[s] = [2]string{rich, plain}
	}
	return rich, plain
}

func marks(s string) (n int) {
	for i := range len(s) {
		switch s[i] {
		case '*', '_', '`', '~':
			n++
		}
	}
	return n
}

// Plain is the text without marks, for a notification.
func Plain(s string) string {
	if _, p := Render(s); p != "" {
		return p
	}
	return s
}

// cells is how many a table in the text could have: each row gets as many as the line
// below the head has, also if little is written in it.
func cells(s string) int {
	columns := 0
	for l := range strings.SplitSeq(s, "\n") {
		if strings.Trim(l, "-:| \t\r>") == "" {
			columns = max(columns, strings.Count(l, "|")+1)
		}
	}
	return columns * (strings.Count(s, "\n") + 1)
}

func prepare(s string) (src []byte, ok bool) {
	// Nobody writes so many marks, but they would take long.
	if len(s) > most || strings.ContainsRune(s, 0) || strings.Count(s, "[") > 500 || marks(s) > 2000 || cells(s) > mostCells || deepQuote.MatchString(s) {
		return nil, false
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = dashes.ReplaceAllStringFunc(s, func(l string) string {
		if t := strings.ReplaceAll(l, " ", ""); len(t) > 2 && strings.Trim(t, "-") == "" || strings.HasPrefix(strings.TrimLeft(l, " "), "- ") {
			return l // a line across, or a list
		}
		i := strings.IndexAny(l, "-:")
		return l[:i] + "\\" + l[i:]
	})
	return []byte(s), true
}

func render(s string) (rich, plain string) {
	src, ok := prepare(s)
	if !ok {
		return "", ""
	}
	doc := reader.Parser().Parse(text.NewReader(src))
	w := &writer{src: src}
	w.children(doc, 0)
	if !w.formatted {
		return "", ""
	}
	return w.rich.String(), strings.TrimSpace(w.plain.String())
}

type writer struct {
	src         []byte
	rich, plain strings.Builder
	formatted   bool
}

func (w *writer) tag(s string) { w.rich.WriteString(s) }

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) || r == '\u2060' { // the editor puts that next to signs
			return -1
		}
		return r
	}, s)
}

func (w *writer) text(s string) {
	s = printable(s)
	w.rich.WriteString(html.EscapeString(s))
	w.plain.WriteString(s)
}

func (w *writer) line() {
	if s := w.plain.String(); s != "" && !strings.HasSuffix(s, "\n") {
		w.plain.WriteString("\n")
	}
}

func (w *writer) children(n ast.Node, depth int) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		w.node(c, depth)
	}
}

func (w *writer) in(open, close string, n ast.Node, depth int) {
	w.formatted = true
	w.tag(open)
	w.children(n, depth+1)
	w.tag(close)
}

// lines writes what is to be shown letter by letter.
func (w *writer) lines(n ast.Node) {
	w.formatted = true
	w.line()
	var b strings.Builder
	for i := range n.Lines().Len() {
		l := n.Lines().At(i)
		b.Write(l.Value(w.src))
	}
	w.tag(`<pre style="white-space: pre-wrap">`)
	w.text(strings.TrimRight(b.String(), "\n"))
	w.tag("</pre>")
	w.line()
}

func (w *writer) node(n ast.Node, depth int) {
	if depth > deepest {
		// As it is written, so that nothing is lost.
		w.raw(n)
		return
	}
	switch n := n.(type) {
	case *ast.Paragraph:
		if n.PreviousSibling() != nil || n.Parent().Kind() != ast.KindListItem { // else it goes on after the "- "
			w.line()
		}
		w.tag("<p>")
		w.children(n, depth+1)
		w.tag("</p>")
		w.line()
	case *ast.TextBlock:
		w.children(n, depth+1)
		w.line()
	case *ast.Heading:
		w.line()
		h := fmt.Sprint("h", min(n.Level+1, 4)) // not larger than the name of the page, nor smaller than the text
		w.in("<"+h+">", "</"+h+">", n, depth)
		w.line()
	case *ast.ThematicBreak:
		w.formatted = true
		w.line()
		w.tag("<hr/>")
	case *ast.Blockquote:
		w.line()
		w.in("<blockquote>", "</blockquote>", n, depth)
		w.line()
	case *ast.CodeBlock, *ast.FencedCodeBlock:
		w.lines(n)
	case *ast.List:
		w.line()
		if n.IsOrdered() {
			w.in(fmt.Sprintf(`<ol start="%d">`, min(max(n.Start, 0), 1_000_000)), "</ol>", n, depth)
		} else {
			w.in("<ul>", "</ul>", n, depth)
		}
	case *ast.ListItem:
		w.line()
		w.plain.WriteString("- ")
		w.in("<li>", "</li>", n, depth)
		w.line()
	case *ast.Text:
		was := n.Segment.Value(w.src)
		now := unescape(was)
		// Without the signs that are only there so that others are no signs.
		w.formatted = w.formatted || !bytes.Equal(was, now) && !bytes.HasPrefix(was, []byte(`\-`)) && !bytes.HasPrefix(was, []byte(`\:`))
		w.text(string(now))
		if n.SoftLineBreak() || n.HardLineBreak() {
			w.tag("<br/>") // as people write it
			w.plain.WriteString("\n")
		}
	case *ast.String:
		w.text(string(n.Value))
	case *ast.CodeSpan:
		w.formatted = true
		w.tag("<code>")
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			if t, ok := c.(*ast.Text); ok {
				w.text(strings.ReplaceAll(string(t.Segment.Value(w.src)), "\n", " "))
			}
		}
		w.tag("</code>")
	case *ast.Emphasis:
		if n.Level >= 2 {
			w.in("<b>", "</b>", n, depth)
		} else {
			w.in("<i>", "</i>", n, depth)
		}
	case *east.Strikethrough:
		w.in("<s>", "</s>", n, depth)
	case *ast.Link:
		w.link(string(n.Destination), n, depth)
	case *ast.AutoLink:
		to := string(n.URL(w.src))
		if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(strings.ToLower(to), "mailto:") {
			to = "mailto:" + to
		}
		if good, ok := target(to); ok {
			w.formatted = true
			w.tag(`<a href="` + html.EscapeString(good) + `">`)
			w.text(string(n.Label(w.src)))
			w.tag("</a>")
		} else {
			w.text(string(n.Label(w.src)))
		}
	case *ast.Image:
		// Not loaded. Whoever wants to can follow it.
		w.link(string(n.Destination), n, depth)
	case *east.Table:
		w.line()
		w.in(`<table border="1" cellspacing="0" cellpadding="4">`, "</table>", n, depth)
		w.line()
	case *east.TableHeader:
		w.in("<tr>", "</tr>", n, depth)
		w.line()
	case *east.TableRow:
		w.in("<tr>", "</tr>", n, depth)
		w.line()
	case *east.TableCell:
		if n.Parent().Kind() == east.KindTableHeader {
			w.in("<th>", "</th>", n, depth)
		} else {
			w.in("<td>", "</td>", n, depth)
		}
		w.plain.WriteString(" ")
	case *east.TaskCheckBox:
		w.formatted = true
		if n.IsChecked {
			// U+FE0E asks for the plain sign, as Qt has nothing to show for the emoji.
			w.rich.WriteString("\u2611\ufe0e ")
			w.plain.WriteString("\u2611 ")
		} else {
			w.text("\u2610 ")
		}
	default:
		w.children(n, depth+1)
	}
}

func (w *writer) link(to string, n ast.Node, depth int) {
	good, ok := target(string(unescape([]byte(to))))
	if !ok {
		w.children(n, depth+1)
		w.text(" (" + to + ")") // nothing is hidden
		return
	}
	before := w.plain.Len()
	w.in(`<a href="`+html.EscapeString(good)+`">`, "", n, depth)
	if w.plain.Len() == before {
		w.text(good)
	}
	w.tag("</a>")
}

// target says whether a link can be offered, and how it is written.
func target(s string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" || u.User != nil { // https://bank.example@elsewhere.example misleads
			return "", false
		}
	case "mailto":
	default:
		return "", false
	}
	return u.String(), true
}

func unescape(b []byte) []byte {
	return util.UnescapePunctuations(util.ResolveEntityNames(util.ResolveNumericReferences(b)))
}

// raw writes the text below a node without more structure.
func (w *writer) raw(n ast.Node) {
	ast.Walk(n, func(c ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		switch c := c.(type) {
		case *ast.Text:
			w.text(string(c.Segment.Value(w.src)) + " ")
		case *ast.CodeBlock, *ast.FencedCodeBlock:
			w.lines(c)
		case *ast.AutoLink:
			w.text(string(c.Label(w.src)))
		}
		return ast.WalkContinue, nil
	})
}
