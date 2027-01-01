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
	for _, m := range regexp.MustCompile(`shots/([a-z]+\.png)`).FindAllStringSubmatch(read(t, "index.html"), -1) {
		if err := os.WriteFile(filepath.Join(shots, m[1]), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := build("Othername", shots, "../../docs/guides", out); err != nil {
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
	if err != nil || pages < 10 {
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
