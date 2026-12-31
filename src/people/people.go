// Package people keeps what the user's devices know about people, in the synced
// files: which devices are whose, and whom the user trusts. The user is one of
// them.
//
//	people/<person>/devices/<device>/<time>-mine.txt or -gone.txt
//	people/<person>/link.json
package people

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"

	"personalsync/identity"
	"personalsync/person"
	"personalsync/store"
)

// Dir is the folder in the synced files.
const Dir = "people"

// mostDevices keeps a person from filling the disk with statements.
const mostDevices = 50

// Link is what the user has decided about a person.
type Link struct {
	Trusted bool `json:"trusted"`           // to connect directly, once both have it
	Met     bool `json:"met,omitempty"`     // a device of theirs was connected, so they trust the user too
	Ignored bool `json:"ignored,omitempty"` // do not show their posts
	// Order has devices to try first, instead of the order that the person gave.
	Order []identity.ID `json:"order,omitempty"`
}

// Person is what is known about one.
type Person struct {
	ID   person.ID
	Link Link
	// Statements has the one that counts for each device.
	Statements map[identity.ID]person.Statement
}

// Has says whether a device is this person's.
func (p Person) Has(d identity.ID) bool {
	s, ok := p.Statements[d]
	return ok && !s.Removed
}

// Devices returns those that are this person's, in the same order everywhere.
func (p Person) Devices() []identity.ID {
	var out []identity.ID
	for d := range p.Statements {
		if p.Has(d) {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(x, y identity.ID) int { return cmp.Compare(string(x[:]), string(y[:])) })
	return out
}

// Directory reads and writes them.
type Directory struct {
	Files *store.Store

	mu      sync.Mutex
	changed <-chan struct{} // closed when all has to be read again
	all     map[person.ID]Person
	writing sync.Mutex
}

func folder(id person.ID) string { return path.Join(Dir, id.String()) }

// Path is a file about a person that belongs to another part of the program.
func Path(id person.ID, name string) string { return path.Join(folder(id), name) }

func short(d identity.ID) string { return strings.TrimSuffix(d.Onion(), ".onion") }

func file(s person.Statement) string {
	what := "mine"
	if s.Removed {
		what = "gone"
	}
	return path.Join(folder(s.Person), "devices", short(s.Device), fmt.Sprintf("%d-%s.txt", s.Time.UnixNano(), what))
}

// All returns everyone. The result must not be changed.
func (d *Directory) All() map[person.ID]Person {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.changed != nil {
		select {
		case <-d.changed:
		default:
			return d.all
		}
	}
	d.changed = d.Files.Changed() // before reading, so that nothing is missed
	all := map[person.ID]Person{}
	for _, r := range d.Files.List(Dir) {
		parts := strings.Split(r.Path, "/")
		if len(parts) < 3 {
			continue
		}
		id, err := person.Parse(parts[1])
		if err != nil {
			continue
		}
		p, ok := all[id]
		if !ok {
			p = Person{ID: id, Statements: map[identity.ID]person.Statement{}}
		}
		switch {
		case parts[2] == "devices" && len(parts) == 5:
			b, _, err := d.Files.Read(r.Path)
			if err != nil {
				continue
			}
			s, err := person.ParseStatement(strings.TrimSpace(string(b)))
			if err != nil || s.Person != id {
				continue
			}
			if old, ok := p.Statements[s.Device]; !ok || s.Newer(old) {
				p.Statements[s.Device] = s
			}
		case parts[2] == "link.json" && len(parts) == 3:
			if b, _, err := d.Files.Read(r.Path); err == nil {
				json.Unmarshal(b, &p.Link) // if it is damaged, nobody is trusted
			}
		}
		all[id] = p
	}
	d.all = all
	return all
}

// Get returns one person, who has no devices if not known.
func (d *Directory) Get(id person.ID) Person {
	p, ok := d.All()[id]
	if !ok {
		p = Person{ID: id, Statements: map[identity.ID]person.Statement{}}
	}
	return p
}

// Record keeps a statement if it is news. Whoever calls this decides whether that
// person is worth remembering.
func (d *Directory) Record(s person.Statement) error {
	d.writing.Lock()
	defer d.writing.Unlock()
	p := d.Get(s.Person)
	old, ok := p.Statements[s.Device]
	if ok && !s.Newer(old) {
		return nil
	}
	if !ok && len(p.Statements) >= mostDevices {
		return errors.New("too many devices for one person")
	}
	// Several devices may learn it separately, and then have the same file.
	if _, err := d.Files.Import(file(s), []byte(s.String()+"\n"), s.Time); err != nil {
		return err
	}
	if ok {
		d.Files.Remove(file(old), nil) // it no longer counts, so this may fail
	}
	return nil
}

// SetLink changes what the user has decided about a person.
func (d *Directory) SetLink(id person.ID, change func(*Link)) error {
	d.writing.Lock()
	defer d.writing.Unlock()
	l := d.Get(id).Link
	l.Order = slices.Clone(l.Order)
	change(&l)
	b, err := json.MarshalIndent(l, "", " ")
	if err != nil {
		return err
	}
	_, err = d.Files.Write(Path(id, "link.json"), append(b, '\n'), nil)
	return err
}
