package phone

import (
	"slices"
	"testing"
)

func (e *env) members(title string) (n int) {
	id := ""
	for _, g := range e.tables["groups"] {
		if g["title"] == title && g["deleted"] != "1" {
			id = g["_id"]
		}
	}
	for _, r := range e.tables["data"] {
		if id != "" && r["mimetype"] == groupKind && r["data1"] == id {
			n++
		}
	}
	return n
}

func TestGroups(t *testing.T) {
	e := start(t)
	const ann, bob = "contacts/personal/ann.vcf", "contacts/personal/bob.vcf"
	e.write(ann, "BEGIN:VCARD\nVERSION:3.0\nUID:ann\nFN:Ann\nN:;Ann;;;\nCATEGORIES:Work,Tea\\, coffee\nEND:VCARD\n")
	e.write(bob, "BEGIN:VCARD\nVERSION:3.0\nUID:bob\nFN:Bob\nN:;Bob;;;\nCATEGORIES:Work\nEND:VCARD\n")
	e.sync()
	if e.members("Work") != 2 || e.members("Tea, coffee") != 1 || len(e.tables["groups"]) != 2 {
		t.Fatal(e.tables)
	}
	raw := func(p string) Row { return e.row("raw_contacts", "sourceid", p) }

	// An app makes a group and puts somebody in.
	id := e.insert("groups", Row{"title": "Family", "account_name": "Kothawoc", "account_type": "io.github.kothawoc.app", "dirty": "1"})
	e.insert("data", Row{"raw_contact_id": raw(bob)["_id"], "mimetype": groupKind, "data1": id})
	raw(bob)["dirty"] = "1"
	e.sync()
	e.has(e.read(bob), "CATEGORIES:Work,Family")

	// It is renamed, and another deleted. No contact is marked.
	g := e.row("groups", "title", "Family")
	g["title"], g["dirty"] = "Relatives", "1"
	g = e.row("groups", "title", "Work")
	g["deleted"], g["dirty"] = "1", "1"
	e.tables["data"] = slices.DeleteFunc(e.tables["data"], func(r Row) bool { return r["mimetype"] == groupKind && r["data1"] == g["_id"] })
	e.sync()
	e.has(e.read(bob), "CATEGORIES:Relatives")
	e.has(e.read(ann), "CATEGORIES:Tea\\, coffee")

	// Somebody leaves one on the phone. What another program does arrives too.
	e.tables["data"] = slices.DeleteFunc(e.tables["data"], func(r Row) bool {
		return r["mimetype"] == groupKind && r["raw_contact_id"] == raw(bob)["_id"]
	})
	raw(bob)["dirty"] = "1"
	e.sync()
	e.has(e.read(bob), "!CATEGORIES")
	e.write(ann, "BEGIN:VCARD\nVERSION:3.0\nUID:ann\nFN:Ann\nN:;Ann;;;\nCATEGORIES:Club\nEND:VCARD\n")
	e.sync()
	// The one made for a file has gone, that of the user stays.
	if e.members("Club") != 1 || len(e.tables["groups"]) != 2 || e.row("groups", "title", "Relatives") == nil {
		t.Error(e.tables["groups"])
	}

	// An edit from before the phone had groups must not empty them.
	raw(ann)["sync1"], raw(ann)["dirty"] = "2:00", "1"
	e.tables["data"] = slices.DeleteFunc(e.tables["data"], func(r Row) bool { return r["mimetype"] == groupKind })
	e.sync()
	e.has(e.read(ann), "CATEGORIES:Club")
	if e.members("Club") != 1 {
		t.Error("not put in again")
	}
}
