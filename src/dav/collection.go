package dav

import (
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/emersion/go-ical"
)

// A collection is a folder. What is known about it is kept in small files, one
// for each detail, so that changes to different details do not clash. The
// names are those of the "vdir" convention, plus "components".
const (
	nameFile        = "displayname"
	descriptionFile = "description"
	colorFile       = "color"
	componentsFile  = "components"

	// defaultName is offered when there are no collections. Nothing is stored
	// until it is used, so that two new devices do not each make one.
	defaultName = "personal"
)

var allComponents = []string{ical.CompEvent, ical.CompToDo, ical.CompJournal}

type info struct {
	name, description, color string
	components               []string
}

func (i info) accepts(comp string) bool { return slices.Contains(i.components, comp) }

func (s *Server) detail(dir, file string) string {
	b, _, err := s.Store.Read(path.Join(dir, file))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s *Server) info(dir string) info {
	i := info{
		name:        s.detail(dir, nameFile),
		description: s.detail(dir, descriptionFile),
		color:       s.detail(dir, colorFile),
	}
	if i.name == "" {
		i.name = fromFile(path.Base(dir))
		if i.name == defaultName {
			i.name = "Personal"
		}
	}
	for _, c := range strings.Fields(s.detail(dir, componentsFile)) {
		if slices.Contains(allComponents, c) {
			i.components = append(i.components, c)
		}
	}
	if len(i.components) == 0 {
		i.components = allComponents
	}
	return i
}

// stored lists the collections that have any files.
func (s *Server) stored(k kind) []string {
	var out []string
	for _, r := range s.Store.List(k.dir) {
		rest := strings.TrimPrefix(r.Path, k.dir+"/")
		name, _, inside := strings.Cut(rest, "/")
		if dir := path.Join(k.dir, name); inside && name[0] != '.' && !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}

func (s *Server) collections(k kind) []string {
	out := s.stored(k)
	if len(s.own(k)) == 0 {
		out = append(out, path.Join(k.dir, defaultName))
	}
	return out
}

func (s *Server) exists(k kind, dir string) bool { return slices.Contains(s.collections(k), dir) }

const (
	nsDAV     = "DAV:"
	nsCalDAV  = "urn:ietf:params:xml:ns:caldav"
	nsCardDAV = "urn:ietf:params:xml:ns:carddav"
	nsApple   = "http://apple.com/ns/ical/"
)

type property struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
	Comps   []struct {
		Name string `xml:"name,attr"`
	} `xml:"urn:ietf:params:xml:ns:caldav comp"`
}

type change struct {
	Props []struct {
		List []property `xml:",any"`
	} `xml:"DAV: prop"`
}

type request struct {
	Set    []change `xml:"DAV: set"`
	Remove []change `xml:"DAV: remove"`
}

var validColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}([0-9A-Fa-f]{2})?$`)

// detailFor says which file a property is kept in and what to write.
func detailFor(k kind, p property) (file, value string, ok bool) {
	text := strings.Join(strings.Fields(p.Text), " ")
	switch p.XMLName {
	case xml.Name{Space: nsDAV, Local: "displayname"}:
		return nameFile, text, true
	case xml.Name{Space: nsCalDAV, Local: "calendar-description"}, xml.Name{Space: nsCardDAV, Local: "addressbook-description"}:
		return descriptionFile, text, true
	case xml.Name{Space: nsApple, Local: "calendar-color"}:
		return colorFile, text, k == calendars && (text == "" || validColor.MatchString(text))
	case xml.Name{Space: nsCalDAV, Local: "supported-calendar-component-set"}:
		var names []string
		for _, c := range p.Comps {
			if n := strings.ToUpper(c.Name); slices.Contains(allComponents, n) {
				names = append(names, n)
			}
		}
		return componentsFile, strings.Join(names, " "), k == calendars && len(names) > 0
	}
	return "", "", false
}

func (s *Server) setDetail(dir, file, value string) error {
	p := path.Join(dir, file)
	if value == "" {
		if err := s.Store.Remove(p, nil); err != nil && s.detail(dir, file) != "" {
			return err
		}
		return nil
	}
	_, err := s.Store.Write(p, []byte(value+"\n"), nil)
	return err
}

func (s *Server) create(k kind, dir, name string) error {
	// Programs may be using the default one, which must not disappear.
	if def := path.Join(k.dir, defaultName); len(s.own(k)) == 0 && dir != def {
		if err := s.setDetail(def, nameFile, "Personal"); err != nil {
			return err
		}
	}
	// This is also what makes an empty collection exist.
	return s.setDetail(dir, nameFile, name)
}

func (s *Server) drop(dir string) error {
	// First what says whose it is, so that nobody takes this for changes to it.
	if err := s.Store.Remove(path.Join(dir, SharedFile), nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, f := range s.Store.List(dir) {
		if err := s.Store.Remove(f.Path, nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// manageCollection handles requests that make, change or delete a whole
// collection. It reports false if this is not one.
func (s *Server) manageCollection(w http.ResponseWriter, r *http.Request) bool {
	switch r.Method {
	case "MKCALENDAR", "MKCOL", "PROPPATCH", http.MethodDelete:
	default:
		return false
	}
	clean := path.Clean(r.URL.Path)
	k := calendars
	if strings.HasPrefix(clean, contacts.home()) {
		k = contacts
	}
	level := strings.Count(clean, "/")
	if !strings.HasPrefix(clean, k.home()) || level > 3 {
		if r.Method == http.MethodDelete && level > 3 {
			return false // one object
		}
		http.Error(w, "not possible here", http.StatusForbidden)
		return true
	}
	dir, err := k.collection(r.URL.Path)
	if err != nil {
		http.Error(w, "bad name", http.StatusForbidden)
		return true
	}
	fail := func(err error) {
		s.Log.Warn("cannot change collection", "path", dir, "err", err)
		http.Error(w, "could not be saved", http.StatusInternalServerError)
	}

	if r.Method == http.MethodDelete {
		if !s.exists(k, dir) {
			http.NotFound(w, r)
			return true
		}
		if err := s.drop(dir); err != nil {
			fail(err)
			return true
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	}

	var req request
	if err := xml.NewDecoder(r.Body).Decode(&req); err != nil && (r.Method == "PROPPATCH" || !errors.Is(err, io.EOF)) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return true
	}
	creating := r.Method != "PROPPATCH"
	if creating {
		if r.Method == "MKCALENDAR" && k != calendars {
			http.Error(w, "not possible here", http.StatusForbidden)
			return true
		}
		if s.exists(k, dir) && slices.Contains(s.stored(k), dir) {
			http.Error(w, "already exists", http.StatusMethodNotAllowed)
			return true
		}
		if err := s.create(k, dir, fromFile(path.Base(dir))); err != nil {
			fail(err)
			return true
		}
	} else if !s.exists(k, dir) {
		http.NotFound(w, r)
		return true
	}

	var done, refused []xml.Name
	apply := func(changes []change, remove bool) error {
		for _, c := range changes {
			for _, ps := range c.Props {
				for _, p := range ps.List {
					file, value, ok := detailFor(k, p)
					if remove {
						value = ""
					}
					if !ok && !(remove && file != "") || !creating && file == componentsFile {
						refused = append(refused, p.XMLName)
						continue
					}
					if file == nameFile && value == "" {
						value = fromFile(path.Base(dir))
					}
					if err := s.setDetail(dir, file, value); err != nil {
						return err
					}
					done = append(done, p.XMLName)
				}
			}
		}
		return nil
	}
	if err := errors.Join(apply(req.Set, false), apply(req.Remove, true)); err != nil {
		fail(err)
		return true
	}
	if creating {
		w.WriteHeader(http.StatusCreated)
		return true
	}
	writeResults(w, r.URL.EscapedPath(), done, refused)
	return true
}

func writeResults(w http.ResponseWriter, href string, done, refused []xml.Name) {
	type prop struct {
		List []struct{ XMLName xml.Name }
	}
	type propstat struct {
		Prop   prop   `xml:"DAV: prop"`
		Status string `xml:"DAV: status"`
	}
	var out struct {
		XMLName  xml.Name `xml:"DAV: multistatus"`
		Response struct {
			Href      string     `xml:"DAV: href"`
			PropStats []propstat `xml:"DAV: propstat"`
		} `xml:"DAV: response"`
	}
	out.Response.Href = href
	for status, names := range map[string][]xml.Name{"HTTP/1.1 200 OK": done, "HTTP/1.1 403 Forbidden": refused} {
		if len(names) == 0 {
			continue
		}
		ps := propstat{Status: status}
		for _, n := range names {
			ps.Prop.List = append(ps.Prop.List, struct{ XMLName xml.Name }{n})
		}
		out.Response.PropStats = append(out.Response.PropStats, ps)
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	io.WriteString(w, xml.Header)
	xml.NewEncoder(w).Encode(out)
}
