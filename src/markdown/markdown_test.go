package markdown

import (
	"encoding/xml"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRender(t *testing.T) {
	for _, c := range [][3]string{
		{"Hello", "", ""},
		{"Two\nlines", "", ""},
		{"Hello\n-- \nAnna", "", ""},
		{"a\n-", "", ""},
		{"a\n:-:\nb", "", ""},
		{"a *b*\n\n---\n\nc", "<p>a <i>b</i></p><hr/><p>c</p>", "a b\nc"},
		{"a snake_case_name, 2 * 3 * 4 and a < b", "", ""},
		{"**b** *i* ~~s~~ `x<y`", "<p><b>b</b> <i>i</i> <s>s</s> <code>x&lt;y</code></p>", "b i s x<y"},
		{"one\n*two*", "<p>one<br/><i>two</i></p>", "one\ntwo"},
		{"# Big\ntext", "<h2>Big</h2><p>text</p>", "Big\ntext"},
		{"- a\n- [x] b", "<ul><li>a</li><li>\u2611\ufe0e b</li></ul>", "- a\n- \u2611 b"},
		{"3. c\n4. d", `<ol start="3"><li>c</li><li>d</li></ol>`, "- c\n- d"},
		{"> said\n\nyes", "<blockquote><p>said</p></blockquote><p>yes</p>", "said\nyes"},
		{"```sh\nls <a>\n  x\n```", `<pre style="white-space: pre-wrap">ls &lt;a&gt;` + "\n  x</pre>", "ls <a>\n  x"},
		{"[here](https://x.example/?a=1&b=2)", `<p><a href="https://x.example/?a=1&amp;b=2">here</a></p>`, "here"},
		{"see https://x.example/a.", `<p>see <a href="https://x.example/a">https://x.example/a</a>.</p>`, "see https://x.example/a."},
		{"![cat](https://x.example/c.png)", `<p><a href="https://x.example/c.png">cat</a></p>`, "cat"},
		{"![](https://x.example/c.png)", `<p><a href="https://x.example/c.png">https://x.example/c.png</a></p>`, "https://x.example/c.png"},
		{"[x](javascript:alert(1)) *", "", ""},
		{"*y* [x](file:///etc/passwd)", "<p><i>y</i> x (file:///etc/passwd)</p>", "y x (file:///etc/passwd)"},
		{"*y* [x](https://bank.example@bad.example/)", "<p><i>y</i> x (https://bank.example@bad.example/)</p>", "y x (https://bank.example@bad.example/)"},
		{"*y* <img src='http://x.example/a.png'>", "<p><i>y</i> &lt;img src=&#39;http://x.example/a.png&#39;&gt;</p>", ""},
		{"<b>no</b>", "", ""},
		{"*a &lt;img&gt;*", "<p><i>a &lt;img&gt;</i></p>", "a <img>"},
		{"|a|b|\n|-|-|\n|1|2|", `<table border="1" cellspacing="0" cellpadding="4"><tr><th>a</th><th>b</th></tr><tr><td>1</td><td>2</td></tr></table>`, "a b \n1 2"},
	} {
		rich, plain := Render(c[0])
		if strings.Contains(c[0], "<img src") {
			// Its address may become a link, but it stays text.
			if strings.Contains(rich, "<img") || !strings.Contains(rich, "&lt;img") {
				t.Errorf("%q: %q", c[0], rich)
			}
			continue
		}
		if rich != c[1] || plain != c[2] {
			t.Errorf("%q:\n got %q, %q\nwant %q, %q", c[0], rich, plain, c[1], c[2])
		}
	}
}

var allowed = strings.Fields("p br b i s code pre a ul ol li h3 h4 h5 h6 hr blockquote table tr th td")

// harmless looks whether there is anything that should not be.
func harmless(t *testing.T, s string) {
	rich, _ := Render(s)
	d := xml.NewDecoder(strings.NewReader("<x>" + rich + "</x>"))
	d.Entity = xml.HTMLEntity
	for first := true; ; first = false {
		x, err := d.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("%q gives %q: %v", s, rich, err)
		}
		e, ok := x.(xml.StartElement)
		if !ok || first {
			continue
		}
		if !slices.Contains(allowed, e.Name.Local) {
			t.Fatalf("%q gives a tag %s", s, e.Name.Local)
		}
		for _, a := range e.Attr {
			switch {
			case a.Name.Local == "href" && e.Name.Local == "a":
				if to, ok := target(a.Value); !ok || to != a.Value {
					t.Fatalf("%q gives a link to %q", s, a.Value)
				}
			case e.Name.Local == "table", e.Name.Local == "pre" && a.Value == "white-space: pre-wrap", e.Name.Local == "ol" && a.Name.Local == "start":
			default:
				t.Fatalf("%q gives %s", s, a.Name.Local)
			}
		}
	}
}

func FuzzRender(f *testing.F) {
	for _, s := range []string{"*a* [b](http://c \"d\") ![e](f)", "<img src=x onerror=1>", "&lt;img&gt; &#60;b&#62; *x*", "- a\n  - b\n\n        c", "|a|\n|-|\n|`b`|", "<http://a.b/\"><img>", "a\n===\n~~~\n\"'<>&", "www.a.b/<i> x@y.z"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if strings.ToValidUTF8(s, "") == s {
			harmless(t, s)
		}
	})
}

// Nobody can make the app stand still with a post.
func TestQuick(t *testing.T) {
	for name, s := range map[string]string{
		"quotes": strings.Repeat(">", most-1) + "a", "brackets": strings.Repeat("[", most), "stars": strings.Repeat("*a ", most/3), "lists": strings.Repeat("- ", most/2),
		"ticks": strings.Repeat("`a", most/2), "links": strings.Repeat("[a](", most/4), "both": strings.Repeat("*a_ ", most/4), "table": "|" + strings.Repeat("a|", most/8) + "\n|" + strings.Repeat("-|", most/8) + "\n|a|", "tilde": strings.Repeat("~~a ", most/4), "urls": strings.Repeat("http://a.b ", most/11), "ats": strings.Repeat("a@", most/2),
	} {
		began := time.Now()
		harmless(t, s)
		if d := time.Since(began); d > time.Second {
			t.Errorf("%s: %v", name, d)
		}
	}
}

func TestLooseList(t *testing.T) {
	if _, p := Render("- one\n\n- **two**\n\n  more"); p != "- one\n- two\nmore" {
		t.Errorf("%q", p)
	}
}

func TestEscaped(t *testing.T) {
	if r, p := Render(`5 \* 3 \_x\_`); r != "<p>5 * 3 _x_</p>" || p != "5 * 3 _x_" {
		t.Errorf("%q %q", r, p)
	}
}
