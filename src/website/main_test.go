package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Every link and picture is there, and every text in every language.
func TestBuild(t *testing.T) {
	out, shots := t.TempDir(), t.TempDir()
	for _, n := range []string{"en/devices", "en/calendars", "en/device", "en/talk", "en/feed", "en/pair", "en/remote", "en/programs", "de/feed"} {
		for _, end := range []string{".webp", "-dark.webp"} {
			f := filepath.Join(shots, n+end)
			if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	o := options{"https://example.org/me", "https://example.org/me/site", shots, "../.."}
	for _, l := range languages {
		w, err := newWords(l.Code, "../gui/i18n")
		if err == nil {
			err = build(o, l, w, out)
		}
		if err != nil {
			t.Fatal(l.Code, err)
		}
		for _, m := range w.missing {
			t.Errorf("%s: not translated: %s", l.Code, m)
		}
		for en, to := range w.pairs {
			if !w.used[en] {
				t.Errorf("%s: no longer needed: %s", l.Code, en)
			}
			// Links, code and what is bold are the same.
			for _, r := range []*regexp.Regexp{number, regexp.MustCompile("`[^`]*`"), regexp.MustCompile(`\*\*`), regexp.MustCompile("127[.0-9]+|[0-9]{4,}")} {
				a, b := r.FindAllString(en, -1), r.FindAllString(to, -1)
				slices.Sort(a)
				if slices.Sort(b); !slices.Equal(a, b) {
					t.Errorf("%s: %q in %q", l.Code, b, to)
				}
			}
			// What the window says is quoted as it is there.
			for _, m := range bold.FindAllStringSubmatch(en, -1) {
				if w.labels[m[1]] != "" && !strings.Contains(to, m[0]) {
					t.Errorf("%s: %s is not in %q", l.Code, m[0], to)
				}
			}
		}
	}
	if err := files(o, out); err != nil {
		t.Fatal(err)
	}
	// Pictures are in the language of the page, or else in English.
	for _, want := range []string{`"../shots/de/feed.webp"`, `"../shots/de/feed-dark.webp"`, `"../shots/en/talk.webp"`} {
		if !strings.Contains(read(t, filepath.Join(out, "de/index.html")), want) {
			t.Error("no", want)
		}
	}
	link, pages := regexp.MustCompile(`(?:href|src)="([^"]+)"`), 0
	err := filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(p) != ".html" {
			return err
		}
		pages++
		s := read(t, p)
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
	// The projects have links, and the texts that stand for something are gone.
	made := read(t, filepath.Join(out, "credits.html"))
	for _, want := range []string{"https://github.com/mjl-/mox", "https://www.anthropic.com", "https://ffmpeg.org"} {
		if !strings.Contains(made, `href="`+want) {
			t.Error("no link to", want)
		}
	}
	if strings.Contains(read(t, filepath.Join(out, "downloads.html")), "(REPORTS") {
		t.Error("something was not filled in")
	}
	if err != nil || pages < 12*len(languages) {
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
