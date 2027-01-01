package markdown

import (
	"bufio"
	"encoding/json"
	"html"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// TestEditor compares the look of each letter in the editor with what others
// see. The file is what gui/tests/editor.qml writes if it is told "show".
func TestEditor(t *testing.T) {
	name := os.Getenv("EDITOR_SHOWS")
	if name == "" {
		t.Skip("EDITOR_SHOWS is not set")
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	parts := regexp.MustCompile(`<[^>]*>|&[^;]+;|[^<&]`)
	n := 0
	for s := bufio.NewScanner(f); s.Scan(); n++ {
		var x struct{ MD, Looks string }
		if err := json.Unmarshal(s.Bytes(), &x); err != nil {
			t.Fatal(err)
		}
		rich, _ := Render(x.MD)
		if rich == "" {
			rich = html.EscapeString(x.MD)
		}
		in := map[string]int{}
		var looks strings.Builder
		for _, p := range parts.FindAllString(rich, -1) {
			if p[0] == '<' {
				tag := strings.Trim(strings.Fields(strings.Trim(p, "<>"))[0], "/")
				if p[1] == '/' {
					in[tag]--
				} else {
					in[tag]++
				}
				continue
			}
			for _, c := range html.UnescapeString(p) {
				if unicode.IsSpace(c) || c == '\u2610' || c == '\u2611' {
					continue
				}
				look := min(in["b"], 1) + 2*min(in["i"], 1) + 4*min(in["s"], 1)
				if in["code"]+in["pre"] > 0 {
					look = 8
				}
				looks.WriteRune(c)
				looks.WriteByte(byte('0' + look))
			}
		}
		if looks.String() != x.Looks {
			t.Errorf("%q\nwritten %s\nseen    %s", x.MD, x.Looks, looks.String())
		}
	}
	if n < 100 {
		t.Error("only", n)
	}
}
