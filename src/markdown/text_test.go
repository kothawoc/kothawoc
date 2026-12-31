package markdown

import (
	"strings"
	"testing"
)

func TestText(t *testing.T) {
	for _, c := range [][2]string{
		{"Just text", ""},
		{"Who **walks** *on* ~~Monday~~ `a*b`?\nMe", "Who walks on Monday a*b?\nMe\n"},
		{"# Big\n## Less\n### Small\ntext", "Big\n===\n\nLess\n----\n\nSmall\n\ntext\n"},
		{"a:\n- one\n- *two*\n  - in\n    more\n\nend", "a:\n\n- one\n- two\n  - in\n    more\n\nend\n"},
		{"3. a\n4. b\n\n   c", "3. a\n\n4. b\n\n   c\n"},
		{"- [x] done\n- [ ] not", "- [x] done\n- [ ] not\n"},
		{"> **a**\n>\n> b\n> > c", "> a\n>\n> b\n>\n> > c\n"},
		{"see [here](https://e.org/a_b) and https://e.org/ and <me@e.org> ![p](https://e.org/p)", "see here (https://e.org/a_b) and https://e.org/ and me@e.org p (https://e.org/p)\n"},
		{"**b** [x](javascript:a)", "b x (javascript:a)\n"},
		{"```\n*a*\n\n  b\n```", "*a*\n\n      b\n"},
		{"|a|b|\n|-|-|\n|**1**|2|", "a | b\n1 | 2\n"},
		{"**me**\n-- \nyou \x1b[31m", "me\n--\nyou [31m\n"},
	} {
		if got := Text(c[0]); got != c[1] {
			t.Errorf("%q:\n got %q\nwant %q", c[0], got, c[1])
		}
	}
}

func FuzzText(f *testing.F) {
	f.Add("> - **a** [b](c)\n\n1. `x`\n|a|\n|-|")
	f.Fuzz(func(t *testing.T, s string) {
		out := Text(s)
		if len(out) > 60*len(s)+100 {
			t.Error("grows")
		}
		if strings.ContainsAny(out, "\x1b\r\x00") {
			t.Errorf("%q", out)
		}
		if rich, _ := Render(s); (rich == "") != (out == "") {
			t.Errorf("%q: %q but %q", s, rich, out)
		}
	})
}
