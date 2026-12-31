package phone

import (
	"bytes"
	"errors"
	"slices"

	"github.com/emersion/go-vcard"
)

// The groups of a contact, "labels" in some apps, are its categories. Android has
// a table for them, and rows that say who is in which.
const (
	groupKind = mime + "group_membership"
	allGroups = "content://" + contactsAuthority + "/groups"
)

// groupTable has the groups of our account.
type groupTable struct {
	title map[string]string // by id
	id    map[string]string // by title
}

func categories(c vcard.Card) (l []string) {
	for _, f := range c[vcard.FieldCategories] {
		for _, v := range f.List() {
			if !slices.Contains(l, v) {
				l = append(l, v)
			}
		}
	}
	return l
}

// recategorise puts one category in place of another. Either can be "".
func recategorise(c vcard.Card, old, now string) {
	l := categories(c)
	i := slices.Index(l, old)
	switch {
	case i >= 0 && (now == "" || slices.Contains(l, now)):
		l = slices.Delete(l, i, i+1)
	case i >= 0:
		l[i] = now
	case now == "" || slices.Contains(l, now):
		return
	default:
		l = append(l, now)
	}
	if delete(c, vcard.FieldCategories); len(l) > 0 {
		c.Add(vcard.FieldCategories, vcard.NewList(vcard.FieldCategories, l))
	}
}

func (s *Sync) groupsURI() string { return s.uri(contactsAuthority + "/groups") }

// readGroups reads them, after passing on those that were renamed or deleted on
// the phone. Android marks no contact for that. Column sync1 has the title that
// the files know, and sync2 tells that a group was made here, not by the user.
func (s *Sync) readGroups() error {
	s.groups = groupTable{map[string]string{}, map[string]string{}}
	l, err := s.System.Query(s.groupsURI(), []string{"_id", "title", "sync1", "sync2", "dirty", "deleted"}, "account_name=? AND account_type=?", s.mine())
	if err != nil {
		return err
	}
	var errs []error
	for _, g := range l {
		one := []string{g["_id"]}
		op := Op{Do: "update", URI: s.groupsURI(), Values: Row{"sync1": g["title"], "sync2": "", "dirty": "0"}, Where: "_id=?", Args: one}
		switch was := g["sync1"]; {
		case g["deleted"] == "1":
			if was != "" {
				err = s.recategoriseAll(was, "")
			}
			op = Op{Do: "delete", URI: s.groupsURI(), Where: "_id=?", Args: one}
		case was != g["title"]:
			if was != "" {
				err = s.recategoriseAll(was, g["title"])
			}
		case g["dirty"] == "" || g["dirty"] == "0":
			s.addGroup(g["_id"], g["title"])
			continue
		default:
			op.Values = Row{"dirty": "0"}
		}
		if err == nil {
			_, err = s.System.Apply(contactsAuthority, []Op{op})
		}
		if err != nil {
			errs = append(errs, err)
			err = nil
		}
		if g["deleted"] != "1" {
			s.addGroup(g["_id"], g["title"])
		}
	}
	return errors.Join(errs...)
}

func (s *Sync) addGroup(id, title string) {
	s.groups.title[id] = title
	if s.groups.id[title] == "" {
		s.groups.id[title] = id
	}
}

func (s *Sync) recategoriseAll(old, now string) error {
	var errs []error
	for p, r := range s.files("contacts", ".vcf") {
		b, _, err := s.Store.Read(p)
		if err != nil {
			continue
		}
		card, err := vcard.NewDecoder(bytes.NewReader(b)).Decode()
		if err != nil || !slices.Contains(categories(card), old) {
			continue
		}
		errs = append(errs, s.save(p, remembered(r.Hash), func(base []byte) ([]byte, error) {
			card, err := vcard.NewDecoder(bytes.NewReader(base)).Decode()
			if err != nil {
				return nil, err
			}
			recategorise(card, old, now)
			var out bytes.Buffer
			err = vcard.NewEncoder(&out).Encode(card)
			return out.Bytes(), err
		}))
	}
	return errors.Join(errs...)
}

// groupNamed returns the id of a group, which is made if there is none.
func (s *Sync) groupNamed(title string) (string, error) {
	if id := s.groups.id[title]; id != "" {
		return id, nil
	}
	ids, err := s.System.Apply(contactsAuthority, []Op{{Do: "insert", URI: s.groupsURI(), Values: Row{
		"account_name": s.info.Account, "account_type": s.info.Type, "title": title, "group_visible": "1", "sync1": title, "sync2": "1", "dirty": "0"}}})
	if err != nil {
		return "", err
	}
	s.addGroup(ids[0], title)
	return ids[0], nil
}

// cleanGroups removes those that were made here and are not used any more.
func (s *Sync) cleanGroups() error {
	made, err := s.System.Query(s.groupsURI(), []string{"_id"}, "account_name=? AND account_type=? AND sync2=?", append(s.mine(), "1"))
	if err != nil || len(made) == 0 {
		return err
	}
	l, err := s.System.Query(s.uri(contactsAuthority+"/data"), []string{"data1"}, "mimetype=?", []string{groupKind})
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, r := range l {
		used[r["data1"]] = true
	}
	var ops []Op
	for _, g := range made {
		if !used[g["_id"]] {
			ops = append(ops, Op{Do: "delete", URI: s.groupsURI(), Where: "_id=? AND dirty=?", Args: []string{g["_id"], "0"}})
		}
	}
	if len(ops) == 0 {
		return nil
	}
	_, err = s.System.Apply(contactsAuthority, ops)
	return err
}

// titles puts the names of groups in place of their ids.
func titles(l []item, names map[string]string) []item {
	return slices.DeleteFunc(l, func(i item) bool {
		if i.kind == groupKind {
			i.values["data1"] = names[i.values["data1"]]
			return i.values["data1"] == ""
		}
		return false
	})
}

// otherGroups has the names of the groups of all accounts, but for those that
// Android or Google make by themselves.
func (s *Sync) otherGroups() (map[string]string, error) {
	l, err := s.System.Query(allGroups, []string{"_id", "title", "system_id", "auto_add", "favorites", "deleted"}, "", nil)
	out := map[string]string{}
	for _, g := range l {
		if g["system_id"] == "" && g["auto_add"] != "1" && g["favorites"] != "1" && g["deleted"] != "1" {
			out[g["_id"]] = g["title"]
		}
	}
	return out, err
}
