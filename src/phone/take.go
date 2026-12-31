package phone

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-vcard"

	"personalsync/pim"
	"personalsync/store"
)

// A Source is an account of another app that has contacts, or the phone itself.
type Source struct {
	Type  string `json:"type"` // "" for the phone itself
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Not in the name of our account, so that all are seen.
const (
	allRaw  = "content://" + contactsAuthority + "/raw_contacts"
	allData = "content://" + contactsAuthority + "/data"
)

func (s *Sync) open() error {
	info, err := s.System.Open()
	if err != nil {
		return err
	}
	if !info.Allowed {
		return ErrNotAllowed
	}
	s.info = info
	return nil
}

func (s *Sync) others() ([]Row, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	l, err := s.System.Query(allRaw, []string{"_id", "sourceid", "account_name", "account_type", "deleted"}, "", nil)
	return slices.DeleteFunc(l, func(r Row) bool {
		_, err := strconv.ParseInt(r["_id"], 10, 64)
		return r["account_type"] == s.info.Type || r["deleted"] == "1" || err != nil
	}), err
}

func sourceOf(r Row) Source {
	t, n := r["account_type"], r["account_name"]
	// Some makers have an account for what is only on the phone.
	if t == "" || t == n || strings.HasPrefix(t, "vnd.sec.contact.") {
		return Source{}
	}
	return Source{Type: t, Name: n}
}

// Sources lists where else there are contacts.
func (s *Sync) Sources() ([]Source, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.others()
	if err != nil {
		return nil, err
	}
	n := map[Source]int{}
	for _, r := range l {
		n[sourceOf(r)]++
	}
	out := []Source{}
	for x, count := range n {
		x.Count = count
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Source) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type)) })
	return out, nil
}

var errHave = errors.New("it is there already")

// Take copies the contacts of a source to an address book, and returns how many
// there were. Those that were copied before are left as they are, also if they
// were deleted since, unless again is set. Nothing is changed at the source.
// device makes the names of files differ between phones.
func (s *Sync) Take(from Source, book, device string, again bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.others()
	if err != nil {
		return 0, err
	}
	from.Count = 0
	ids := map[string]string{} // paths by row
	var rows []string
	for _, r := range l {
		if sourceOf(r) != from {
			continue
		}
		key := []string{from.Type, from.Name, r["sourceid"]}
		if r["sourceid"] == "" || from.Type == "" {
			key = []string{device, r["_id"]}
		}
		h := sha256.Sum256([]byte(strings.Join(key, "\x00")))
		p := fmt.Sprintf("%s/%x-%x-%x-%x-%x.vcf", book, h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
		if _, there := s.Store.Stat(p); there || !again && s.Store.Known(p) {
			continue
		}
		ids[r["_id"]] = p
		rows = append(rows, r["_id"])
	}
	names, err := s.otherGroups()
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for part := range slices.Chunk(rows, 100) {
		l, err := s.System.Query(allData, append([]string{"raw_contact_id", "mimetype"}, dataColumns...), "raw_contact_id IN ("+strings.Join(part, ",")+")", nil)
		if err != nil {
			return n, errors.Join(append(errs, err)...)
		}
		data := map[string][]item{}
		pictures := map[string]bool{}
		for _, d := range l {
			id := d["raw_contact_id"]
			if d["mimetype"] == photoKind {
				pictures[id] = true
			} else if len(clean(d["mimetype"], d)) > 0 {
				data[id] = append(data[id], item{kind: d["mimetype"], values: d})
			}
		}
		for _, id := range part {
			if len(data[id]) == 0 {
				continue // some apps have empty ones
			}
			p := ids[id]
			card := newCard(strings.TrimSuffix(p[len(book)+1:], ".vcf"), time.Now())
			change(card, titles(data[id], names))
			if pictures[id] {
				pim.SetPhoto(card, s.pictureOf(id))
			}
			var b bytes.Buffer
			err := vcard.NewEncoder(&b).Encode(card)
			if err == nil {
				err = pim.Check(p, b.Bytes())
			}
			if err == nil {
				_, err = s.Store.Write(p, b.Bytes(), func(r *store.Record) error {
					if r != nil {
						return errHave
					}
					return nil
				})
			}
			if err == nil {
				n++
			} else if !errors.Is(err, errHave) {
				errs = append(errs, err)
			}
		}
	}
	return n, errors.Join(errs...)
}

// pictureOf gives the picture in the best size there is, or nil.
func (s *Sync) pictureOf(id string) []byte {
	if b, err := s.System.Photo(id); err == nil && len(b) > 0 {
		return b
	}
	l, _ := s.System.Query(allData, []string{"data15"}, "raw_contact_id=? AND mimetype=?", []string{id, photoKind})
	for _, r := range l {
		if b, err := base64.StdEncoding.DecodeString(r["data15"]); err == nil && len(b) > 0 {
			return b
		}
	}
	return nil
}
