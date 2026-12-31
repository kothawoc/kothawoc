package dav

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode"

	"personalsync/store"
)

// Collection is a calendar or an address book, as the user sees it.
type Collection struct {
	ID    string `json:"id"` // its folder, such as calendars/personal
	Name  string `json:"name"`
	Color string `json:"color,omitempty"` // such as #3f51b5
	Items int    `json:"items"`
	// If somebody else shares it.
	From  string `json:"from,omitempty"`
	Level string `json:"level,omitempty"`
}

// Calendars and Contacts are the two kinds of collection.
const (
	Calendars = "calendars"
	Contacts  = "contacts"
)

func kindOf(name string) (kind, error) {
	switch name {
	case calendars.dir:
		return calendars, nil
	case contacts.dir:
		return contacts, nil
	}
	return kind{}, fmt.Errorf("%q is neither %q nor %q", name, Calendars, Contacts)
}

// Collections lists all of a kind. There is always at least one.
func Collections(f *store.Store, kind string) ([]Collection, error) {
	k, err := kindOf(kind)
	if err != nil {
		return nil, err
	}
	s := &Server{Store: f}
	out := []Collection{}
	for _, dir := range s.collections(k) {
		i := s.info(dir)
		c := Collection{ID: dir, Name: i.name, Color: i.color}
		if x, ok := SharedIn(f, dir); ok {
			c.From, c.Level = x.From, x.Level
		}
		for _, r := range f.List(dir) {
			if path.Dir(r.Path) == dir && strings.EqualFold(path.Ext(r.Path), k.ext) {
				c.Items++
			}
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Collection) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// folderFor makes a folder name that works everywhere.
func folderFor(name string) string {
	f := strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), "-")
	if r := []rune(f); len(r) > 40 {
		f = string(r[:40])
	}
	if f == "" {
		f = "new"
	}
	return f
}

// Create makes an empty one, and returns its ID.
func Create(f *store.Store, kind, name, color string) (string, error) {
	k, err := kindOf(kind)
	if err != nil {
		return "", err
	}
	name, err = check(k, name, color)
	if err != nil {
		return "", err
	}
	s := &Server{Store: f}
	if slices.ContainsFunc(s.collections(k), func(dir string) bool { return strings.EqualFold(s.info(dir).name, name) }) {
		return "", fmt.Errorf("there is one named %q already", name)
	}
	base := path.Join(k.dir, folderFor(name))
	dir := base
	for n := 2; s.exists(k, dir); n++ {
		dir = fmt.Sprintf("%s-%d", base, n)
	}
	if err := s.create(k, dir, name); err != nil {
		return "", err
	}
	if color != "" {
		return dir, s.setDetail(dir, colorFile, color)
	}
	return dir, nil
}

// CreateIn makes an empty one in a folder whose name is given, such as
// contacts/friends.
func CreateIn(f *store.Store, dir string) error {
	k, err := kindOf(path.Dir(dir))
	if err != nil {
		return err
	}
	name, err := check(k, path.Base(dir), "")
	if err != nil {
		return err
	}
	s := &Server{Store: f}
	if s.exists(k, dir) && slices.Contains(s.stored(k), dir) {
		return fs.ErrExist
	}
	return s.create(k, dir, name)
}

func check(k kind, name, color string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len(name) > 200 {
		return "", errors.New("it needs a name, which must not be very long")
	}
	if color != "" && (k != calendars || !validColor.MatchString(color)) {
		return "", errors.New("only calendars have a colour, written like #3f51b5")
	}
	return name, nil
}

func (s *Server) find(id string) (kind, error) {
	k, err := kindOf(path.Dir(id))
	if err == nil && !s.exists(k, id) {
		err = fmt.Errorf("there is no %q", id)
	}
	return k, err
}

// Change gives it another name, and another colour unless that is "".
func Change(f *store.Store, id, name, color string) error {
	s := &Server{Store: f}
	k, err := s.find(id)
	if err != nil {
		return err
	}
	if name, err = check(k, name, color); err != nil {
		return err
	}
	if err := s.setDetail(id, nameFile, name); err != nil || color == "" {
		return err
	}
	return s.setDetail(id, colorFile, color)
}

// Delete removes it with all that is in it.
func Delete(f *store.Store, id string) error {
	s := &Server{Store: f}
	if _, err := s.find(id); err != nil {
		return err
	}
	return s.drop(id)
}
