// Package i18n has the translations of what the core shows without the window:
// notifications. The window takes its texts from the same files, by way of Qt.
package i18n

import (
	"embed"
	"encoding/xml"
	"regexp"
	"strings"
	"sync"

	"personalsync/app"
)

//go:embed *.ts
var files embed.FS

type pattern struct {
	match *regexp.Regexp
	text  string
}

var (
	mu      sync.RWMutex
	notes   []pattern
	buttons map[string]string
)

// Use sets the language, such as "de". One that there is none of is English.
func Use(code string) error {
	var l []pattern
	m := map[string]string{}
	if b, err := files.ReadFile("personalsync_" + code + ".ts"); err == nil {
		var all struct {
			Contexts []struct {
				Name     string `xml:"name"`
				Messages []struct {
					Source string `xml:"source"`
					Text   struct {
						Type string `xml:"type,attr"`
						Text string `xml:",chardata"`
					} `xml:"translation"`
				} `xml:"message"`
			} `xml:"context"`
		}
		if err := xml.Unmarshal(b, &all); err != nil {
			return err
		}
		place := strings.NewReplacer("%1", "(.+)", "%2", "(.+)")
		for _, c := range all.Contexts {
			for _, x := range c.Messages {
				switch {
				case x.Text.Type == "unfinished" || x.Text.Text == "":
				case c.Name == "CoreButtons":
					m[x.Source] = x.Text.Text
				case c.Name == "CoreNotes":
					r, err := regexp.Compile("(?s)^" + place.Replace(regexp.QuoteMeta(x.Source)) + "$")
					if err != nil {
						return err
					}
					l = append(l, pattern{r, x.Text.Text})
				}
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	notes, buttons = l, m
	return nil
}

// Note translates what the core says itself, and leaves what others wrote.
func Note(n app.Note) app.Note {
	mu.RLock()
	defer mu.RUnlock()
	n.Title = find(n.Title)
	if !n.Quote {
		n.Text = find(n.Text)
	}
	n.Buttons = append([]app.Button(nil), n.Buttons...) // the core may use its own again
	for i, b := range n.Buttons {
		if t, ok := buttons[b.Label]; ok {
			n.Buttons[i].Label = t
		}
	}
	n.ReplyLabel = buttons["Reply"]
	return n
}

// find prefers a text without values, as another may fit too.
func find(s string) string {
	best := ""
	for _, p := range notes {
		v := p.match.FindStringSubmatch(s)
		if v == nil {
			continue
		}
		v = append(v, "", "")
		t := strings.NewReplacer("%1", v[1], "%2", v[2]).Replace(p.text) // both at once, as a value may have a %2 in it
		if v[1] == "" {
			return t
		}
		best = t // the longer ones are last
	}
	if best == "" {
		return s
	}
	return best
}
