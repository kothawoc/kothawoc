package app

import (
	"bytes"
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/emersion/go-vcard"

	"personalsync/dav"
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
	people []Person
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

// people has all numbers. A contact is only read again when it has changed.
func (a *App) people() []Person {
	a.cardsMu.Lock()
	defer a.cardsMu.Unlock()
	next := map[string]readCard{}
	var out []Person
	for _, r := range a.files.List(dav.Contacts) {
		if !strings.EqualFold(path.Ext(r.Path), ".vcf") {
			continue
		}
		c, ok := a.cards[r.Path]
		if !ok || c.hash != r.Hash {
			b, now, err := a.files.Read(r.Path)
			if err != nil {
				continue // it may have just been deleted
			}
			c = readCard{hash: now.Hash}
			if card, err := vcard.NewDecoder(bytes.NewReader(b)).Decode(); err == nil {
				c.people = numbers(card)
			}
		}
		next[r.Path] = c
		out = append(out, c.people...)
	}
	a.cards = next
	return out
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
