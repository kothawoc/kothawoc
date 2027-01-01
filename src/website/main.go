// Command website makes the pages of the website: those in here, and the guides
// in docs/guides. They are plain files that need nothing else, for GitHub Pages
// or any other server.
//
//	website -name PersonalSync -shots PICTURES OUT
package main

import (
	"bytes"
	"embed"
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

//go:embed page.html index.html technical.md style.css
var own embed.FS

var (
	links = regexp.MustCompile(`href="([a-z-]+|README)\.md(#[^"]*)?"`)
	first = regexp.MustCompile(`(?m)^# (.+)$`)
)

type page struct {
	Title, Name, Up string // Up leads to the front page
	Guide           bool
	Body            template.HTML
}

func main() {
	log.SetFlags(0)
	name := flag.String("name", "PersonalSync", "what the application is called")
	shots := flag.String("shots", "", "folder with the pictures of screenshots.sh")
	guides := flag.String("guides", "docs/guides", "folder with the guides")
	flag.Parse()
	if flag.NArg() != 1 || *shots == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := build(*name, *shots, *guides, flag.Arg(0)); err != nil {
		log.Fatal(err)
	}
}

func build(name, shots, guides, out string) error {
	layout, err := template.ParseFS(own, "page.html")
	if err != nil {
		return err
	}
	md := goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParserOptions(parser.WithAutoHeadingID()), goldmark.WithRendererOptions(html.WithUnsafe()))
	// Programs and folders have the name in small letters.
	named := strings.NewReplacer("PersonalSync", name, "personalsync", strings.ToLower(name))
	write := func(to, title, up, body string, guide bool) error {
		var b bytes.Buffer
		if err := layout.Execute(&b, page{title, name, up, guide, template.HTML(named.Replace(body))}); err != nil {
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
	if b, err = own.ReadFile("technical.md"); err != nil {
		return err
	}
	if err := markdown("technical.html", "", b, false); err != nil {
		return err
	}
	l, err := filepath.Glob(filepath.Join(guides, "*.md"))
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
	if b, err = own.ReadFile("style.css"); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "style.css"), b, 0o644); err != nil {
		return err
	}
	// GitHub is not to change anything.
	if err := os.WriteFile(filepath.Join(out, ".nojekyll"), nil, 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(out, "shots"), 0o755); err != nil {
		return err
	}
	l, err = filepath.Glob(filepath.Join(shots, "*.png"))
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
