// Command website makes the pages of the website: those in here, and the guides
// in docs/guides. They are plain files that need nothing else, for GitHub Pages
// or any other server.
//
//	website -name PersonalSync -shots PICTURES OUT
package main

import (
	"bytes"
	"embed"
	"errors"
	"flag"
	"html/template"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
)

//go:embed page.html index.html technical.md downloads.md style.css theme.js
var own embed.FS

var (
	links = regexp.MustCompile(`href="([a-z-]+|README)\.md(#[^"]*)?"`)
	first = regexp.MustCompile(`(?m)^# (.+)$`)
)

type page struct {
	Title, Name, Up string // Up leads to the front page
	Source          string
	Guide           bool
	Languages       []language
	Body            template.HTML
}

// A language can be chosen once its pages are there.
type language struct {
	Code, Name string
	Ready      bool
}

var languages = []language{
	{"en", "English", true}, {"de", "Deutsch", false}, {"es", "Español", false}, {"fr", "Français", false}, {"it", "Italiano", false},
	{"nl", "Nederlands", false}, {"ru", "Русский", false}, {"zh", "简体中文", false}, {"ar", "العربية", false}}

type options struct {
	name, source, shots, guides, credits, rust string
}

func main() {
	log.SetFlags(0)
	var o options
	flag.StringVar(&o.name, "name", "PersonalSync", "what the application is called")
	flag.StringVar(&o.source, "source", "https://github.com/kothawoc/personalsync", "where its source is")
	flag.StringVar(&o.shots, "shots", "", "folder with the pictures of screenshots.sh")
	root := flag.String("root", ".", "folder of the repository")
	flag.Parse()
	if flag.NArg() != 1 || o.shots == "" {
		flag.Usage()
		os.Exit(2)
	}
	o.guides, o.credits, o.rust = *root+"/docs/guides", *root+"/docs/CREDITS.md", *root+"/LICENSES/rust.txt"
	if err := build(o, flag.Arg(0)); err != nil {
		log.Fatal(err)
	}
}

func build(o options, out string) error {
	layout, err := template.ParseFS(own, "page.html")
	if err != nil {
		return err
	}
	md := goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParserOptions(parser.WithAutoHeadingID()), goldmark.WithRendererOptions(html.WithUnsafe()))
	// Programs and folders have the name in small letters.
	named := strings.NewReplacer("PersonalSync", o.name, "personalsync", strings.ToLower(o.name))
	source := named.Replace(o.source)
	made, err := credits(o)
	if err != nil {
		return err
	}
	write := func(to, title, up, body string, guide bool) error {
		var b bytes.Buffer
		if err := layout.Execute(&b, page{title, o.name, up, source, guide, languages, template.HTML(named.Replace(both(body)))}); err != nil {
			return err
		}
		to = filepath.Join(out, to)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		return os.WriteFile(to, b.Bytes(), 0o644)
	}
	markdown := func(to, up string, b []byte, guide bool) error {
		title := ""
		if m := first.FindSubmatch(b); m != nil {
			title = string(m[1])
		}
		var body bytes.Buffer
		// "SOURCE" in the address of a link
		b = bytes.ReplaceAll(b, []byte("](SOURCE"), []byte("]("+source))
		b = bytes.Replace(b, []byte("\nCREDITS\n"), []byte("\n"+made+"\n"), 1)
		if err := md.Convert(b, &body); err != nil {
			return err
		}
		s := links.ReplaceAllStringFunc(body.String(), func(l string) string {
			return strings.Replace(strings.Replace(l, "README.md", "index.md", 1), ".md", ".html", 1)
		})
		return write(to, title, up, `<div class="text">`+s+`</div>`, guide)
	}

	b, err := own.ReadFile("index.html")
	if err != nil {
		return err
	}
	if err := write("index.html", "", "", string(b), false); err != nil {
		return err
	}
	for _, n := range []string{"technical", "downloads"} {
		if b, err = own.ReadFile(n + ".md"); err != nil {
			return err
		}
		if err := markdown(n+".html", "", b, false); err != nil {
			return err
		}
	}
	l, err := filepath.Glob(filepath.Join(o.guides, "*.md"))
	if err != nil {
		return err
	}
	for _, f := range l {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		to := strings.TrimSuffix(filepath.Base(f), ".md")
		if to == "README" {
			to = "index"
		}
		if err := markdown("guides/"+to+".html", "../", b, true); err != nil {
			return err
		}
	}
	for _, n := range []string{"style.css", "theme.js"} {
		if b, err = own.ReadFile(n); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, n), b, 0o644); err != nil {
			return err
		}
	}
	// GitHub is not to change anything.
	if err := os.WriteFile(filepath.Join(out, ".nojekyll"), nil, 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(out, "shots"), 0o755); err != nil {
		return err
	}
	l, err = filepath.Glob(filepath.Join(o.shots, "*.png"))
	if err != nil {
		return err
	}
	for _, f := range l {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, "shots", filepath.Base(f)), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

var (
	image    = regexp.MustCompile(`<img class="shot([^"]*)" src="shots/([a-z]+)\.png"([^>]*)>`)
	internal = regexp.MustCompile(" \\([^()]*`[^()]*\\)") // folders of ours
	crate    = regexp.MustCompile(`(?m)^(\S+) \S+  \((.+)\)  (https?://\S+)$`)
)

// both adds the picture in dark colours to each. The style shows one of them.
func both(body string) string {
	return image.ReplaceAllString(body, `<img class="shot light$1" src="shots/$2.png"$3><img class="shot dark$1" src="shots/$2-dark.png"$3>`)
}

// credits is a list of all that is in use, from the log of credits.
func credits(o options) (string, error) {
	b, err := os.ReadFile(o.credits)
	if err != nil {
		return "", err
	}
	_, s, ok := strings.Cut(string(b), "## In use\n")
	s, _, ok2 := strings.Cut(s, "\n## ")
	if !ok || !ok2 {
		return "", errors.New("the list of credits is not where it was")
	}
	table, rest, _ := strings.Cut(s, "\nIndirect: ")
	out := "| Project | Used for | Licence |\n|---|---|---|\n"
	for l := range strings.Lines(table) {
		// Project, licence, copyright, used for, version
		c := strings.Split(strings.Trim(strings.TrimSpace(l), "|"), " | ")
		if len(c) < 5 || !strings.Contains(c[0], "](") {
			continue
		}
		out += "| " + strings.TrimSpace(c[0]) + " | " + internal.ReplaceAllString(c[3], "") + " | " + c[1] + " |\n"
	}
	rest, _, _ = strings.Cut(rest, " `LICENSES/rust.txt`")
	out += "\nAnd through them: " + rest + "\n\n"

	if b, err = os.ReadFile(o.rust); err != nil {
		return "", err
	}
	out += "<details><summary>The Rust libraries</summary>\n\n"
	seen := map[string]bool{}
	for _, m := range crate.FindAllStringSubmatch(string(b), -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out += "- [" + strings.ReplaceAll(m[1], "_", "\\_") + "](" + m[3] + ") (" + m[2] + ")\n"
		}
	}
	return out + "\n</details>\n", nil
}
