package app

import (
	"bytes"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/emersion/go-vcard"

	"personalsync/person"
	"personalsync/post"
)

// A contact can be sent to a friend, as a card in a conversation. The other one
// decides whether to keep it.

// ContactCard is what the user sees of a contact that is sent or came.
type ContactCard struct {
	ID    string   `json:"id,omitempty"` // of one in the address books here
	Name  string   `json:"name"`
	Lines []string `json:"lines"`          // all else that is in it, for reading
	Kept  bool     `json:"kept,omitempty"` // it is in the address book here
}

const (
	mostCardSent  = 100 << 10 // bytes. A picture that makes it larger is left out.
	mostCardLines = 40
	mostContacts  = 30
)

// fieldsToSend leaves out what the user has noted about somebody, and the IDs and
// keys: who a person is has to come from themselves.
var fieldsToSend = []struct{ field, name string }{
	{vcard.FieldName, ""}, // it is the name in parts
	{vcard.FieldNickname, "Nickname"},
	{vcard.FieldOrganization, "Organization"},
	{vcard.FieldTitle, "Title"},
	{vcard.FieldTelephone, "Telephone"},
	{vcard.FieldEmail, "Mail"},
	{vcard.FieldAddress, "Address"},
	{vcard.FieldURL, "Web"},
	{vcard.FieldBirthday, "Birthday"},
	{vcard.FieldPhoto, "Picture"},
}

// onlyOwnPictures drops those that are not in the card itself. Address books would
// fetch one from elsewhere, which tells its owner when and from where they are used.
func onlyOwnPictures(c vcard.Card) {
	c[vcard.FieldPhoto] = slices.DeleteFunc(c[vcard.FieldPhoto], func(f *vcard.Field) bool {
		v := strings.ToLower(strings.TrimSpace(f.Value))
		return strings.Contains(v, ":") && !strings.HasPrefix(v, "data:")
	})
	if len(c[vcard.FieldPhoto]) == 0 {
		delete(c, vcard.FieldPhoto)
	}
}

// cardToSend is a contact with only what others may have. It is used for those
// that come as well.
func cardToSend(content []byte) (vcard.Card, ContactCard, error) {
	all, err := vcard.NewDecoder(bytes.NewReader(content)).Decode()
	if err != nil {
		return nil, ContactCard{}, errors.New("that contact cannot be read")
	}
	i := ContactCard{Name: clean(all.PreferredValue(vcard.FieldFormattedName), 100, false), Lines: []string{}}
	if i.Name == "" {
		return nil, i, errors.New("that contact has no name")
	}
	version := all.Value(vcard.FieldVersion)
	if version != "3.0" {
		version = "4.0"
	}
	c := vcard.Card{}
	c.SetValue(vcard.FieldVersion, version) // how a picture is written depends on it
	c.SetValue(vcard.FieldFormattedName, i.Name)
	for _, f := range fieldsToSend {
		if l := all[f.field]; len(l) > 0 {
			c[f.field] = l[:min(len(l), 20)]
		}
	}
	onlyOwnPictures(c)
	if text, err := encodeCard(c); err != nil {
		return nil, i, err
	} else if len(text) > mostCardSent {
		delete(c, vcard.FieldPhoto)
		if text, _ = encodeCard(c); len(text) > mostCardSent {
			return nil, i, errors.New("that contact is too large")
		}
	}
	for _, f := range fieldsToSend {
		for _, x := range c[f.field] {
			value := x.Value
			switch f.field {
			case vcard.FieldName:
				continue
			case vcard.FieldPhoto:
				value = "is in it"
			case vcard.FieldTelephone:
				value = strings.TrimPrefix(value, "tel:")
			case vcard.FieldEmail:
				value = strings.TrimPrefix(value, "mailto:")
			case vcard.FieldAddress, vcard.FieldOrganization: // in parts
				value = strings.Join(strings.FieldsFunc(value, func(r rune) bool { return r == ';' || r == '\n' }), ", ")
			}
			if value = clean(value, 200, false); value != "" && len(i.Lines) < mostCardLines {
				i.Lines = append(i.Lines, f.name+": "+value)
			}
		}
	}
	return c, i, nil
}

// findCards looks in the address books, for one to send.
func (a *App) findCards(text string) []ContactCard {
	words := strings.Fields(strings.ToLower(text))
	a.book.mu.Lock()
	a.readBook()
	type found struct{ name, path string }
	var l []found
	for p, c := range a.book.cards {
		name := strings.ToLower(c.name)
		if name != "" && !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, w) }) {
			l = append(l, found{name, p})
		}
	}
	a.book.mu.Unlock()
	slices.SortFunc(l, func(x, y found) int { return strings.Compare(x.name+"\x00"+x.path, y.name+"\x00"+y.path) })
	out := []ContactCard{}
	for _, f := range l {
		if len(out) == mostContacts {
			break
		}
		if content, _, err := a.files.Read(f.path); err == nil {
			if _, i, err := cardToSend(content); err == nil {
				i.ID = f.path
				out = append(out, i)
			}
		}
	}
	return out
}

func (a *App) sayCard(to person.ID, id string) error {
	a.book.mu.Lock()
	a.readBook()
	_, ok := a.book.cards[id]
	a.book.mu.Unlock()
	if !ok {
		return errors.New("that contact is gone")
	}
	content, _, err := a.files.Read(id)
	if err != nil {
		return err
	}
	c, i, err := cardToSend(content)
	if err != nil {
		return err
	}
	text, err := encodeCard(c)
	if err != nil {
		return err
	}
	// The text is for programs that do not show the card.
	_, err = a.writeTalk(to, post.Post{Text: strings.Join(append([]string{"Contact: " + i.Name}, i.Lines...), "\n"), Card: text})
	return err
}

func keptCard(p stored) string { return path.Join("contacts/personal", "card-"+p.Hash()+".vcf") }

func (a *App) cardIn(p stored) *ContactCard {
	if p.Card == "" {
		return nil
	}
	_, i, err := cardToSend([]byte(p.Card))
	if err != nil {
		return nil
	}
	_, _, err = a.files.Read(keptCard(p))
	i.Kept = err == nil
	return &i
}

// keepContact puts a contact that a friend has sent into the address book.
func (a *App) keepContact(id person.ID, key string) error {
	p, err := a.find(id, key)
	if err != nil {
		return err
	}
	if p.Card == "" {
		return errors.New("there is no contact in that message")
	}
	c, _, err := cardToSend([]byte(p.Card))
	if err != nil {
		return err
	}
	where := keptCard(p)
	if _, _, err := a.files.Read(where); err == nil {
		return nil // the user may have changed it since
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	c.SetValue(vcard.FieldUID, "card-"+p.Hash())
	text, err := encodeCard(c)
	if err != nil {
		return err
	}
	_, err = a.files.Write(where, []byte(text), nil)
	a.changed()
	return err
}
