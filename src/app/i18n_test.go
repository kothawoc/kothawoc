package app

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// A translation has to have the places for values that the English text has.
func TestTranslations(t *testing.T) {
	files, _ := filepath.Glob("../gui/i18n/*.ts")
	if len(files) < 3 {
		t.Fatal(files)
	}
	place := regexp.MustCompile(`%\d`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		ok(t, err)
		var all struct {
			Messages []struct {
				Source      string `xml:"source"`
				Translation struct {
					Type string `xml:"type,attr"`
					Text string `xml:",chardata"`
				} `xml:"translation"`
			} `xml:"context>message"`
		}
		ok(t, xml.Unmarshal(b, &all))
		if len(all.Messages) < 1000 {
			t.Error(f, len(all.Messages))
		}
		missing := 0
		for _, m := range all.Messages {
			if m.Translation.Type == "unfinished" {
				missing++ // it appears in English
				continue
			}
			a, b := place.FindAllString(m.Source, -1), place.FindAllString(m.Translation.Text, -1)
			slices.Sort(a)
			slices.Sort(b)
			if m.Translation.Text == "" || !slices.Equal(a, b) {
				t.Errorf("%s: %q is %q", f, m.Source, m.Translation.Text)
			}
		}
		t.Log(f, missing, "missing")
	}
}
