package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every link and picture is there, and the name can be changed.
func TestBuild(t *testing.T) {
	out, shots := t.TempDir(), t.TempDir()
	for _, m := range regexp.MustCompile(`shots/([a-z]+)\.png`).FindAllStringSubmatch(read(t, "index.html"), -1) {
		for _, end := range []string{".png", "-dark.png"} {
			if err := os.WriteFile(filepath.Join(shots, m[1]+end), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := build(options{"Othername", "https://example.org/personalsync", shots, "../../docs/guides", "../../docs/CREDITS.md", "../../LICENSES/rust.txt"}, out); err != nil {
		t.Fatal(err)
	}
	link, pages := regexp.MustCompile(`(?:href|src)="([^"]+)"`), 0
	err := filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(p) != ".html" {
			return err
		}
		pages++
		s := read(t, p)
		// Codes for pairing begin like that in any case.
		if strings.Contains(strings.ToLower(strings.ReplaceAll(s, "PERSONALSYNC:", "")), "personalsync") {
			t.Error("the old name is in", p)
		}
		for _, m := range link.FindAllStringSubmatch(s, -1) {
			file, part, _ := strings.Cut(m[1], "#")
			to := p
			if strings.Contains(file, "://") || m[1] == "" {
				continue // somewhere else, or this page
			}
			if file != "" {
				to = filepath.Join(filepath.Dir(p), file)
			}
			if _, err := os.Stat(to); err != nil {
				t.Error(p, err)
			} else if part != "" && !strings.Contains(read(t, to), `id="`+part+`"`) {
				t.Errorf("%s: %s leads nowhere", p, m[1])
			}
		}
		return nil
	})
	// Every project has a link, and the texts that stand for something are gone.
	made := read(t, filepath.Join(out, "technical.html"))
	for _, want := range []string{"https://github.com/mjl-/mox", "https://www.anthropic.com", "https://ffmpeg.org"} {
		if !strings.Contains(made, `href="`+want) {
			t.Error("no link to", want)
		}
	}
	if n := strings.Count(made, "<li><a href=\"http"); n < 300 {
		t.Error("only", n, "Rust libraries")
	}
	if strings.Contains(made, "CREDITS") || strings.Contains(read(t, filepath.Join(out, "downloads.html")), "SOURCE") {
		t.Error("something was not filled in")
	}
	if err != nil || pages < 11 {
		t.Fatal(pages, err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
