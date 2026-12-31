package phone

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-vcard"

	"personalsync/store"

	"personalsync/pim"
)

const contactsAuthority = "com.android.contacts"

// contacts syncs all address books. Android has only one list for an account.
func (s *Sync) contacts() error {
	raw, data := s.uri(contactsAuthority+"/raw_contacts"), s.uri(contactsAuthority+"/data")
	rows, err := s.System.Query(raw, []string{"_id", "sourceid", "sync1", "dirty", "deleted"}, "account_name=? AND account_type=?", s.mine())
	if err != nil {
		return err
	}
	var errs []error
	fail := func(err error) bool {
		if err != nil {
			errs = append(errs, err)
		}
		return err != nil
	}
	if err := s.readGroups(); err != nil {
		return err
	}
	one := func(r Row) []string { return []string{r["_id"]} }
	drop := func(r Row) error {
		_, err := s.System.Apply(contactsAuthority, []Op{{Do: "delete", URI: raw, Where: "_id=?", Args: one(r)}})
		return err
	}

	// From the phone.
	for i, r := range rows {
		p, mark := r["sourceid"], r["sync1"]
		if r["deleted"] == "1" {
			if (p == "" || !fail(s.remove(p, mark))) && !fail(drop(r)) {
				rows[i] = nil
			}
			continue
		}
		if r["dirty"] == "" || r["dirty"] == "0" {
			continue
		}
		// This mark shows whether it is edited again while we work.
		mine := Row{"dirty": "2"}
		if p == "" {
			p = "contacts/" + s.usualBook() + "/" + newID() + ".vcf"
			mine["sourceid"] = p
		}
		if _, err := s.System.Apply(contactsAuthority, []Op{{Do: "update", URI: raw, Values: mine, Where: "_id=?", Args: one(r), Expect: 1}}); fail(err) {
			rows[i] = nil
			continue
		}
		var list []item
		l, err := s.System.Query(data, append([]string{"mimetype", "data_sync1"}, dataColumns...), "raw_contact_id=?", one(r))
		if fail(err) {
			rows[i] = nil
			continue
		}
		for _, d := range l {
			list = append(list, item{kind: d["mimetype"], values: d})
		}
		list = titles(list, s.groups.title)
		newPhoto, picture, err := s.photoChanged(data, r["_id"])
		if fail(err) {
			rows[i] = nil
			continue
		}
		err = s.save(p, mark, func(base []byte) ([]byte, error) {
			card := newCard(strings.TrimSuffix(p[strings.LastIndex(p, "/")+1:], ".vcf"), time.Now())
			if base != nil {
				if card, err = vcard.NewDecoder(bytes.NewReader(base)).Decode(); err != nil {
					return nil, err
				}
			}
			if mark != "" && !strings.HasPrefix(mark, version) {
				change(card, list, groupKind) // from before the phone was given them
			} else {
				change(card, list)
			}
			if newPhoto {
				pim.SetPhoto(card, picture)
			}
			var b bytes.Buffer
			err := vcard.NewEncoder(&b).Encode(card)
			return b.Bytes(), err
		})
		if fail(err) {
			rows[i] = nil // stays marked, for the next time
			continue
		}
		r["sourceid"], r["sync1"], r["dirty"] = p, "", "2"
	}

	// To the phone.
	files := s.files("contacts", ".vcf")
	have := map[string]bool{}
	var groups []group
	for _, r := range rows {
		if r == nil {
			continue
		}
		f, ok := files[r["sourceid"]]
		if !ok || have[f.Path] {
			if r["sync1"] != "" || r["sourceid"] != "" { // else it was just made there
				groups = append(groups, group{ops: []Op{{Do: "delete", URI: raw, Where: "_id=? AND dirty=?", Args: []string{r["_id"], "0"}}}})
			}
			continue
		}
		have[f.Path] = true
		if r["sync1"] == remembered(f.Hash) {
			s.used[hex.EncodeToString(f.Hash[:])] = true
			continue
		}
		g, ok := s.contact(f, r["_id"], r["dirty"])
		if ok {
			groups = append(groups, g)
		} else if r["dirty"] == "0" {
			groups = append(groups, group{ops: []Op{{Do: "delete", URI: raw, Where: "_id=? AND dirty=?", Args: []string{r["_id"], "0"}}}})
		}
	}
	for p, f := range files {
		// Some may have been left out above because of a problem.
		if !have[p] && s.bad[p] != f.Hash && !slices.ContainsFunc(rows, func(r Row) bool { return r["sourceid"] == p }) {
			if g, ok := s.contact(f, "", ""); ok {
				groups = append(groups, g)
			}
		}
	}
	if len(groups) > 0 {
		// Without this, contacts apps hide those that are in no group.
		groups = append([]group{{ops: []Op{{Do: "insert", URI: s.uri(contactsAuthority + "/settings"), Values: Row{
			"account_name": s.info.Account, "account_type": s.info.Type, "ungrouped_visible": "1", "should_sync": "1"}}}}}, groups...)
	}
	if len(groups) > 0 {
		errs = append(errs, s.apply(contactsAuthority, groups), s.cleanGroups())
	}
	return errors.Join(errs...)
}

var dataColumns = []string{"data1", "data2", "data3", "data4", "data5", "data6", "data7", "data8", "data9", "data10"}

// usualBook is where new contacts go.
func (s *Sync) usualBook() string {
	first := ""
	for _, r := range s.Store.List("contacts") { // also empty ones
		parts := strings.Split(r.Path, "/")
		if len(parts) < 3 || parts[1][0] == '.' {
			continue
		}
		book := parts[1]
		if book == "personal" {
			return book
		}
		if first == "" || book < first {
			first = book
		}
	}
	if first == "" {
		first = "personal"
	}
	return first
}

// contact makes the changes that give a row the content of a file. id is empty
// for a new one.
func (s *Sync) contact(f store.Record, id, dirty string) (group, bool) {
	b, now, err := s.Store.Read(f.Path)
	if err != nil {
		return group{}, false // it may have just been deleted
	}
	card, err := vcard.NewDecoder(bytes.NewReader(b)).Decode()
	if err == nil && isGroup(card) {
		err = errOther
	}
	if err != nil {
		s.skip(now, err)
		return group{}, false
	}
	raw, data := s.uri(contactsAuthority+"/raw_contacts"), s.uri(contactsAuthority+"/data")
	values := Row{"sourceid": f.Path, "sync1": remembered(now.Hash), "dirty": "0"}
	var ops []Op
	if id == "" {
		values["account_name"], values["account_type"] = s.info.Account, s.info.Type
		ops = append(ops, Op{Do: "insert", URI: raw, Values: values})
	} else {
		if dirty == "" {
			dirty = "0"
		}
		ops = append(ops, Op{Do: "update", URI: raw, Values: values, Where: "_id=? AND dirty=?", Args: []string{id, dirty}, Expect: 1},
			Op{Do: "delete", URI: data, Where: "raw_contact_id=?", Args: []string{id}})
	}
	row := func(kind string, v Row, photo []byte) {
		o := Op{Do: "insert", URI: data, Values: Row{"mimetype": kind}, Photo: photo}
		for k, x := range v {
			o.Values[k] = x
		}
		if id == "" {
			o.Back = map[string]int{"raw_contact_id": 0}
		} else {
			o.Values["raw_contact_id"] = id
		}
		ops = append(ops, o)
	}
	for _, i := range items(card) {
		if i.kind == groupKind {
			g, err := s.groupNamed(i.values["data1"])
			if err != nil {
				s.Log.Warn("cannot make a group on the phone", "err", err)
				return group{}, false
			}
			i.values = Row{"data1": g}
		}
		row(i.kind, i.values, nil)
	}
	picture := pim.Photo(card)
	if len(picture) > 0 {
		row(photoKind, nil, picture)
	}
	if err := s.keepCopy(now.Hash, b); err != nil {
		s.Log.Warn("cannot keep a copy", "err", err)
	}
	return group{ops, func(ids []string) error {
		if len(picture) == 0 {
			return nil
		}
		if id == "" {
			id = ids[0]
		}
		return s.markPhoto(data, id)
	}}, true
}

// Android makes pictures smaller. What it has made is remembered in the row, to
// know later whether an app has set another one.

func thumbnail(l []Row) (sum, marked, id string) {
	for _, d := range l {
		if b, _ := base64.StdEncoding.DecodeString(d["data15"]); len(b) > 0 {
			h := sha256.Sum256(b)
			return hex.EncodeToString(h[:8]), d["data_sync1"], d["_id"]
		}
	}
	return "", "", ""
}

func (s *Sync) photoRow(data, id string) ([]Row, error) {
	return s.System.Query(data, []string{"_id", "data15", "data_sync1"}, "raw_contact_id=? AND mimetype=?", []string{id, photoKind})
}

func (s *Sync) markPhoto(data, id string) error {
	l, err := s.photoRow(data, id)
	if err != nil {
		return err
	}
	sum, _, row := thumbnail(l)
	if sum == "" {
		return nil // Android could not read it
	}
	_, err = s.System.Apply(contactsAuthority, []Op{{Do: "update", URI: data, Values: Row{"data_sync1": sum}, Where: "_id=?", Args: []string{row}}})
	return err
}

// photoChanged says whether an app has set or removed the picture.
func (s *Sync) photoChanged(data, id string) (bool, []byte, error) {
	l, err := s.photoRow(data, id)
	if err != nil {
		return false, nil, err
	}
	sum, marked, _ := thumbnail(l)
	if sum == marked && sum != "" {
		return false, nil, nil
	}
	if sum == "" {
		// Removing leaves an empty row, or one with the mark, or none. A file whose
		// picture Android could not read has none either, and keeps it.
		return len(l) > 0 && l[0]["data_sync1"] != "", nil, nil
	}
	b, err := s.System.Photo(id)
	return err == nil && len(b) > 0, b, err
}
