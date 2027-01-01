package markdown

import (
	"strings"
	"testing"
	"time"
)

// Texts of others must not take all memory or much time.
func TestHostile(t *testing.T) {
	for name, s := range map[string]string{
		"table":  strings.Repeat("|a", 700) + "\n" + strings.Repeat("|-", 700) + "\n" + strings.Repeat("a\n", 2000),
		"lists":  strings.Repeat("- ", 9000) + "x",
		"lists2": strings.Repeat("- ", 90) + "x\n" + strings.Repeat(strings.Repeat(" ", 180)+"y\n\n", 90),
		"less":   strings.Repeat("<a", 9900),
		"less2":  strings.Repeat("<", 19900),
		"ends":   strings.Repeat("](", 9900),
		"www":    strings.Repeat("www.", 4900),
		"numb":   strings.Repeat("1. ", 6000) + "x",
		"amp":    strings.Repeat("&#", 9900),
		"back":   strings.Repeat("\\", 19900),
		"mail":   strings.Repeat("a@", 9900),
		"http":   strings.Repeat("http://", 2800),
		"bang":   strings.Repeat("![", 490) + strings.Repeat("](a)", 490),
		"quoted": "> " + strings.Repeat("|a", 700) + "\n> " + strings.Repeat("|-", 700) + "\n" + strings.Repeat("> a\n", 2000),
	} {
		start := time.Now() // it was minutes once
		rich, _ := render(s)
		d := time.Since(start)
		if d > 20*time.Second || len(rich) > 1<<20 {
			t.Errorf("%s: %v, %d bytes", name, d, len(rich))
		}
	}
	if rich, _ := render("|a|b|\n|-|-|\n" + strings.Repeat("|1|2|\n", 1000)); !strings.Contains(rich, "<table") {
		t.Error("an ordinary long table is not shown as one")
	}
}
