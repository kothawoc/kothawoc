package app

import (
	"bytes"
	"cmp"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/emersion/go-vcard"

	"personalsync/dav"
	"personalsync/group"
	"personalsync/person"
	"personalsync/store"
)

// Person is a telephone number in one of the address books.
type Person struct {
	Name   string `json:"name"`
	Number string `json:"number"`
	Kind   string `json:"kind"` // such as "cell" or "work", if known
}

type readCard struct {
	hash   store.Hash
	name   string
	people []Person
	emails []string
	// If it has a person's ID.
	person  person.ID
	contact contact
}

const mostPeople = 6

// findPeople looks for those with all of the words in their name, or with that
// number.
func (a *App) findPeople(text string) []Person {
	words := strings.Fields(strings.ToLower(text))
	if len(words) == 0 {
		return []Person{}
	}
	number := onlyDigits(text)
	out := []Person{}
	for _, p := range a.people() {
		name := strings.ToLower(p.Name)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, w) }) || len(number) > 2 && strings.Contains(onlyDigits(p.Number), number) {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(x, y Person) int {
		return cmp.Or(cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), cmp.Compare(x.Number, y.Number))
	})
	out = slices.Compact(out)
	return out[:min(len(out), mostPeople)]
}

func onlyDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, s)
}

// book is what the address books have, read again when something changed.
type book struct {
	mu      sync.Mutex
	changed <-chan struct{}
	cards   map[string]readCard // by path
	numbers []Person
	persons map[person.ID]contact
	emails  map[string][]mailOwner // by address; only of the user's own address books
}

// mailOwner is a contact with some mail address.
type mailOwner struct {
	person person.ID // may be empty
	path   string
}

// contact is a card in an address book that has a person's ID.
type contact struct {
	path, name string
	keys       []*vcard.Field
}

func (a *App) people() []Person {
	a.book.mu.Lock()
	defer a.book.mu.Unlock()
	a.readBook()
	return a.book.numbers
}

// contacts are the people with a card. The result must not be changed.
func (a *App) contacts() map[person.ID]contact {
	a.book.mu.Lock()
	defer a.book.mu.Unlock()
	a.readBook()
	return a.book.persons
}

// readBook reads only the contacts that have changed. a.book.mu is held.
func (a *App) readBook() {
	b := &a.book
	if b.changed != nil {
		select {
		case <-b.changed:
		default:
			return
		}
	}
	b.changed = a.files.Changed() // before reading, so that nothing is missed
	next := map[string]readCard{}
	b.numbers, b.persons, b.emails = nil, map[person.ID]contact{}, map[string][]mailOwner{}
	shared := map[string]bool{}
	for _, r := range a.files.List(dav.Contacts) {
		dir := path.Dir(r.Path)
		if _, ok := shared[dir]; !ok {
			_, shared[dir] = dav.SharedIn(a.files, dir)
		}
		if !strings.EqualFold(path.Ext(r.Path), ".vcf") {
			continue
		}
		c, ok := b.cards[r.Path]
		if !ok || c.hash != r.Hash {
			content, now, err := a.files.Read(r.Path)
			if err != nil {
				continue // it may have just been deleted
			}
			c = readCard{hash: now.Hash}
			if card, err := vcard.NewDecoder(bytes.NewReader(content)).Decode(); err == nil {
				c.people, c.emails = numbers(card), emails(card)
				c.name = clean(card.PreferredValue(vcard.FieldFormattedName), 100, false)
				if id, err := person.Parse(card.Value(group.PersonField)); err == nil {
					c.person = id
					c.contact = contact{path: r.Path, name: c.name, keys: card[vcard.FieldKey]}
				}
			}
		}
		next[r.Path] = c
		b.numbers = append(b.numbers, c.people...)
		if !shared[dir] {
			for _, m := range c.emails {
				b.emails[m] = append(b.emails[m], mailOwner{c.person, r.Path})
			}
		}
		if _, twice := b.persons[c.person]; c.contact.path != "" && !twice && !shared[dir] {
			b.persons[c.person] = c.contact
		}
	}
	b.cards = next
}

func numbers(c vcard.Card) []Person {
	name := clean(cmp.Or(c.PreferredValue(vcard.FieldFormattedName), c.PreferredValue(vcard.FieldOrganization)), 100, false)
	var out []Person
	for _, f := range c[vcard.FieldTelephone] {
		n, err := dialable(strings.Split(f.Value, ";")[0]) // as an address it may have an extension
		if err != nil || name == "" {
			continue
		}
		p := Person{Name: name, Number: n}
		for _, t := range f.Params.Types() {
			if t = strings.ToLower(t); slices.Contains([]string{"cell", "home", "work"}, t) {
				p.Kind = t
			}
		}
		out = append(out, p)
	}
	return out
}
