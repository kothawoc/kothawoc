package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	coreVerb  = regexp.MustCompile(`%[+#]?[a-z]`)
	corePlace = regexp.MustCompile(`%[12]`)
	coreEntry = regexp.MustCompile(`(?m)^    QT_TRANSLATE_NOOP\("(Core[A-Z][a-z]+)", (".*")\),$`)
)

const hole = "\x00" // where a value goes

// flat is the text that an expression makes, with holes.
func flat(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.BasicLit:
		if s, err := strconv.Unquote(e.Value); err == nil && e.Kind == token.STRING {
			return s
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return flat(e.X) + flat(e.Y)
		}
	}
	return hole
}

func format(s string) string {
	s = strings.ReplaceAll(s, "%%", "\x01")
	s = strings.ReplaceAll(s, "%q", `"`+hole+`"`)
	return strings.ReplaceAll(coreVerb.ReplaceAllString(s, hole), "\x01", "%")
}

// The window translates what the core says with the table in coretexts.cpp, and
// notifications with that in corenotes.cpp, so a text that was changed in the core has to be changed there too.
func TestCoreTexts(t *testing.T) {
	known := map[string]bool{}
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if e, ok := n.(ast.Expr); ok {
				if s := flat(e); s != hole {
					known[s], known[format(s)] = true, true
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	table, err := os.ReadFile("../gui/coretexts.cpp")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := os.ReadFile("../gui/corenotes.cpp")
	if err != nil {
		t.Fatal(err)
	}
	table = append(table, notes...)
	all := coreEntry.FindAllStringSubmatch(string(table), -1)
	if n := strings.Count(string(table), "QT_TRANSLATE_NOOP("); len(all) != n || n == 0 {
		t.Fatalf("read %d of %d texts; each needs a line of its own", len(all), n)
	}
	seen := map[string]bool{}
	for _, m := range all {
		text, err := strconv.Unquote(m[2])
		if err != nil {
			t.Fatal(m[2], err)
		}
		if seen[m[1]+text] {
			t.Errorf("twice in the table: %q", text)
		}
		seen[m[1]+text] = true
		s := corePlace.ReplaceAllString(text, hole)
		// Another error is often added with "%w: %w" or "%w (%w)".
		if !known[s] && !known[strings.TrimSuffix(s, ": "+hole)] && !known[strings.TrimSuffix(s, " ("+hole+")")] &&
			// In a notification, a number may follow, or a line of its own.
			!(m[1] == "CoreNotes" && (known[s+" "+hole] || known[strings.TrimSuffix(s, " "+hole)] || known[strings.TrimPrefix(s, hole)])) {
			t.Errorf("the core does not say this any more: %q", text)
		}
	}
	t.Log(len(all), "texts")
}
