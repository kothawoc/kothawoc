package main

import (
	"cmp"
	"embed"
	"encoding/xml"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// A file holds pairs of lines, the English text and its translation, with an empty
// line after each. The pages themselves exist in English only. In the pairs
// "](1)" and "<a 1>" stand for the first link of the text.
//
//go:embed i18n
var pairs embed.FS

// words is what one language has. All of it may be nil, as in English.
type words struct {
	pairs   map[string]string
	labels  map[string]string // what the window of the application says
	used    map[string]bool
	missing []string
}

func newWords(code, labels string) (*words, error) {
	if code == "en" {
		return &words{}, nil
	}
	w := &words{pairs: map[string]string{}, labels: map[string]string{}, used: map[string]bool{}}
	b, err := pairs.ReadFile("i18n/" + code + ".txt")
	if err != nil {
		return nil, err
	}
	for p := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n\n") {
		en, to, ok := strings.Cut(p, "\n")
		if _, twice := w.pairs[en]; !ok || twice || strings.Contains(to, "\n") {
			return nil, fmt.Errorf("%s: not one pair of lines: %q", code, p)
		}
		w.pairs[en] = to
	}
	if b, err = os.ReadFile(labels + "/kothawoc_" + code + ".ts"); err != nil {
		return nil, err
	}
	var ts struct {
		Messages []struct {
			Source      string `xml:"source"`
			Translation string `xml:"translation"`
		} `xml:"context>message"`
	}
	if err := xml.Unmarshal(b, &ts); err != nil {
		return nil, err
	}
	for _, m := range ts.Messages {
		if w.labels[m.Source] == "" {
			w.labels[m.Source] = strings.TrimSpace(m.Translation)
		}
	}
	return w, nil
}

var (
	link    = regexp.MustCompile(`\]\([^()]+\)|<a [^>]*>`)
	number  = regexp.MustCompile(`\]\((\d)\)|<a (\d)>`)
	same    = regexp.MustCompile(`^(Kothawoc|GitHub|IMAP|SMTP|LDAP|NNTP|Matrix|XMPP|Syncthing|Android|AppImage|Fedora|Debian 13|Arch, CachyOS, Manjaro|CalDAV, CardDAV|\{\{if \.Title.*|<a [^>]*>(LDAP|GitHub|Syncthing)</a>)$`)
	bold    = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	nothing = regexp.MustCompile("`[^`]*`|\\{\\{[^}]*\\}\\}|</?[a-z][^>]*>|\\]\\([^()]+\\)") // not to be translated by itself
)

// say translates one text.
func (w *words) say(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	rest := nothing.ReplaceAllString(s, "")
	if w.pairs == nil || !strings.ContainsFunc(rest, unicode.IsLetter) {
		return s
	}
	if l := w.labels[strings.Trim(s, "*")]; same.MatchString(s) || l != "" && bold.FindString(s) == s {
		return strings.Replace(s, strings.Trim(s, "*"), cmp.Or(l, strings.Trim(s, "*")), 1)
	}
	var to []string
	key := link.ReplaceAllStringFunc(s, func(l string) string {
		to = append(to, l)
		if l[0] == '<' {
			return fmt.Sprintf("<a %d>", len(to))
		}
		return fmt.Sprintf("](%d)", len(to))
	})
	t, ok := w.pairs[key]
	if !ok {
		if !slices.Contains(w.missing, key) {
			w.missing = append(w.missing, key)
		}
		return s
	}
	w.used[key] = true
	t = number.ReplaceAllStringFunc(t, func(l string) string {
		if n := int(strings.Trim(l, "](<a >)")[0] - '1'); n < len(to) {
			return to[n]
		}
		return l
	})
	return bold.ReplaceAllStringFunc(t, func(b string) string {
		if l := w.labels[strings.Trim(b, "*")]; l != "" {
			return "**" + l + "**"
		}
		return b
	})
}

var (
	text  = regexp.MustCompile(`>([^<>]+)<`)
	said  = regexp.MustCompile(`((?:alt|title|aria-label|content|data-dark|data-light)=")([^"{]*[a-z] [^"]*|[A-Z][a-z]+)"`)
	block = regexp.MustCompile(`(?s)(<(?:h1|h2|p|li)\b[^>]*>)(.*?)(</(?:h1|h2|p|li)>)`)
)

// attributes translates the texts in them.
func (w *words) attributes(s string) string {
	return said.ReplaceAllStringFunc(s, func(a string) string {
		m := said.FindStringSubmatch(a)
		return m[1] + w.say(m[2]) + `"`
	})
}

// tags translates each piece of text between two tags.
func (w *words) tags(s string) string {
	return text.ReplaceAllStringFunc(w.attributes(s), func(t string) string {
		in := strings.TrimSpace(t[1 : len(t)-1])
		if in == "" {
			return t
		}
		return strings.Replace(t, in, w.say(in), 1)
	})
}

// blocks translates whole paragraphs, with the tags in them.
func (w *words) blocks(s string) string {
	return block.ReplaceAllStringFunc(w.attributes(s), func(b string) string {
		m := block.FindStringSubmatch(b)
		parts := strings.Split(m[2], " · ")
		for i := range parts {
			parts[i] = w.say(parts[i])
		}
		return m[1] + strings.Join(parts, " · ") + m[3]
	})
}

var (
	item    = regexp.MustCompile(`^(\s{0,3}(?:- |\d+\. +|#+ ))(.*)`)
	comment = regexp.MustCompile(`^(\s{4}.*\s# )(.*)`)
)

// markdown translates a page. Every paragraph is one line afterwards.
func (w *words) markdown(s string) string {
	if w.pairs == nil {
		return s
	}
	var out []string
	lines := strings.Split(s, "\n")
	for i := 0; i < len(lines); {
		l := lines[i]
		i++
		// more is the rest of a paragraph.
		more := func() string {
			s := ""
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" && !item.MatchString(lines[i]) && lines[i][0] != '|' {
				s += "\n" + lines[i]
				i++
			}
			return s
		}
		switch {
		case strings.TrimSpace(l) == "":
			out = append(out, "")
		case strings.HasPrefix(l, "<"):
			out = append(out, w.tags(l+more()))
		case strings.HasPrefix(l, "    "):
			if m := comment.FindStringSubmatch(l); m != nil {
				l = m[1] + w.say(m[2])
			}
			out = append(out, l)
		case l[0] == '|':
			c := strings.Split(strings.Trim(l, "|"), "|")
			for i := range c {
				c[i] = " " + w.say(c[i]) + " "
			}
			out = append(out, "|"+strings.Join(c, "|")+"|")
		default:
			if m := item.FindStringSubmatch(l); m != nil && strings.Contains(m[1], "#") {
				out = append(out, m[1]+w.say(m[2]))
			} else if m != nil {
				out = append(out, m[1]+w.say(m[2]+more()))
			} else {
				out = append(out, w.say(l+more()))
			}
		}
	}
	return strings.Join(out, "\n")
}
