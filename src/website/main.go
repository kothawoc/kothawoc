// Command website makes the pages of the website: those in here, and the guides
// in docs/guides. They are plain files that need nothing else, for GitHub Pages
// or any other server.
//
//	website -shots PICTURES OUT
//
// With -missing de it lists what that language does not have yet.
package main

import (
	"bytes"
	"embed"
	"flag"
	"fmt"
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

//go:embed page.html index.html technical.md downloads.md style.css theme.js icon.png
var own embed.FS

var (
	links   = regexp.MustCompile(`href="([a-z-]+|README)\.md(#[^"]*)?"`)
	heading = regexp.MustCompile(`<h[1-6] id="[^"]*"`)
	first   = regexp.MustCompile(`(?m)^# (.+)$`)
)

type page struct {
	Title           string
	Up, Root        string // lead to the front page in this language, and to the one in English
	Source, Reports string
	Path            string // below the folder of the language
	Guide           bool
	Language        language
	Languages       []language
	Body            template.HTML
}

type language struct{ Code, Name string }

// Folder is where its pages are.
func (l language) Folder() string {
	if l.Code == "en" {
		return ""
	}
	return l.Code + "/"
}

func (l language) Dir() string {
	if l.Code == "ar" {
		return "rtl"
	}
	return "ltr"
}

var languages = []language{
	{"en", "English"}, {"de", "Deutsch"}, {"es", "Español"}, {"fr", "Français"}, {"it", "Italiano"},
	{"nl", "Nederlands"}, {"ru", "Русский"}, {"zh", "简体中文"}, {"ar", "العربية"}}

type options struct {
	source, reports, shots, root string
}

func main() {
	log.SetFlags(0)
	var o options
	flag.StringVar(&o.source, "source", "https://github.com/kothawoc/kothawoc", "where the icon of the source leads")
	flag.StringVar(&o.reports, "reports", "https://github.com/kothawoc/kothawoc", "the repository that takes reports")
	flag.StringVar(&o.shots, "shots", "", "folder with the pictures of screenshots.sh")
	flag.StringVar(&o.root, "root", ".", "folder of the repository")
	missing := flag.String("missing", "", "code of a language")
	flag.Parse()
	if flag.NArg() != 1 || o.shots == "" {
		flag.Usage()
		os.Exit(2)
	}
	for _, l := range languages {
		w, err := newWords(l.Code, o.root+"/src/gui/i18n")
		if err == nil {
			err = build(o, l, w, flag.Arg(0))
		}
		if err != nil {
			log.Fatal(err)
		}
		if l.Code == *missing {
			fmt.Println(strings.Join(w.missing, "\n"))
		} else if len(w.missing) > 0 {
			log.Printf("%s: %d texts are in English", l.Code, len(w.missing))
		}
	}
	if err := files(o, flag.Arg(0)); err != nil {
		log.Fatal(err)
	}
}

// build makes the pages in one language.
func build(o options, in language, w *words, out string) error {
	b, err := own.ReadFile("page.html")
	if err != nil {
		return err
	}
	layout, err := template.New("").Parse(w.tags(string(b)))
	if err != nil {
		return err
	}
	md := goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParserOptions(parser.WithAutoHeadingID()), goldmark.WithRendererOptions(html.WithUnsafe()))
	write := func(to, title, up, body string, guide bool) error {
		var b bytes.Buffer
		root := up
		if in.Code != "en" {
			root += "../"
		}
		if err := layout.Execute(&b, page{title, up, root, o.source, o.reports, to, guide, in, languages, template.HTML(o.both(body, root, in.Code))}); err != nil {
			return err
		}
		to = filepath.Join(out, in.Folder(), to)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		return os.WriteFile(to, b.Bytes(), 0o644)
	}
	render := func(s string) (string, error) {
		var b bytes.Buffer
		err := md.Convert([]byte(strings.ReplaceAll(s, "](REPORTS", "]("+o.reports)), &b)
		return b.String(), err
	}
	markdown := func(to, up string, b []byte, guide bool) error {
		html, err := render(w.markdown(string(b)))
		if err != nil {
			return err
		}
		title := ""
		if m := first.FindStringSubmatch(w.markdown(string(b))); m != nil {
			title = m[1]
		}
		attributes := ""
		if in.Code != "en" {
			// Links within the pages use the names that the headings have in English.
			english, err := render(string(b))
			if err != nil {
				return err
			}
			ids := heading.FindAllString(english, -1)
			html = heading.ReplaceAllStringFunc(html, func(string) string {
				id := ids[0]
				ids = ids[1:]
				return id
			})
			if to == "credits.html" {
				attributes = ` lang="en" dir="ltr"`
			}
		}
		s := links.ReplaceAllStringFunc(html, func(l string) string {
			return strings.Replace(strings.Replace(l, "README.md", "index.md", 1), ".md", ".html", 1)
		})
		return write(to, title, up, `<div class="text"`+attributes+`>`+s+`</div>`, guide)
	}

	if b, err = own.ReadFile("index.html"); err != nil {
		return err
	}
	if err := write("index.html", "", "", w.blocks(string(b)), false); err != nil {
		return err
	}
	if b, err = os.ReadFile(o.root + "/docs/CREDITS.md"); err != nil {
		return err
	}
	nobody := w
	w = &words{} // these stay in English
	err = markdown("credits.html", "", b, false)
	if w = nobody; err != nil {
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
	l, err := filepath.Glob(filepath.Join(o.root, "docs/guides/*.md"))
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
	return nil
}

// files adds what all languages share.
func files(o options, out string) error {
	for _, n := range []string{"style.css", "theme.js", "icon.png"} {
		b, err := own.ReadFile(n)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, n), b, 0o644); err != nil {
			return err
		}
	}
	b, err := os.ReadFile(filepath.Join(o.root, "src/packaging/kothawoc.svg"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "icon.svg"), b, 0o644); err != nil {
		return err
	}
	// GitHub is not to change anything.
	if err := os.WriteFile(filepath.Join(out, ".nojekyll"), nil, 0o644); err != nil {
		return err
	}
	to := map[string]string{"guides/pictures": filepath.Join(o.root, "docs/guides/pictures")}
	for _, l := range languages {
		to["shots/"+l.Code] = filepath.Join(o.shots, l.Code)
		if l.Code != "en" {
			to["guides/pictures/"+l.Code] = filepath.Join(o.root, "docs/guides/pictures", l.Code)
		}
	}
	for to, from := range to {
		l, err := filepath.Glob(filepath.Join(from, "*.*"))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(out, to), 0o755); err != nil {
			return err
		}
		for _, f := range l {
			b, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(out, to, filepath.Base(f)), b, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

// image is a picture of the window. The guides have a copy in English, for those who read them elsewhere.
var image = regexp.MustCompile(`<img class="shot([^"]*)" src="(?:shots|pictures)/([a-z]+)\.webp"([^>]*)>`)

// program is a picture of another program. Those in other languages are in folders.
var program = regexp.MustCompile(`<img src="pictures/([^"/]+)"`)

// both gives each picture in the language of the page if there is one, and adds that in dark
// colours. The style shows one of them.
func (o options) both(body, root, code string) string {
	body = image.ReplaceAllStringFunc(body, func(s string) string {
		m := image.FindStringSubmatch(s)
		in := code
		if _, err := os.Stat(filepath.Join(o.shots, code, m[2]+"-dark.webp")); err != nil {
			in = "en"
		}
		of := func(colours, end string) string {
			return `<img class="shot ` + colours + m[1] + `" src="` + root + "shots/" + in + "/" + m[2] + end + `.webp"` + m[3] + `>`
		}
		return of("light", "") + of("dark", "-dark")
	})
	return program.ReplaceAllStringFunc(body, func(s string) string {
		n := program.FindStringSubmatch(s)[1]
		if _, err := os.Stat(filepath.Join(o.root, "docs/guides/pictures", code, n)); err == nil {
			n = code + "/" + n
		}
		return `<img src="` + root + "guides/pictures/" + n + `"`
	})
}
