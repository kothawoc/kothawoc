package store

import (
	"errors"
	"testing"

	"personalsync/disk"
)

var errNoSpace = errors.New("no space left")

// fullDisk takes nothing new, and fullFile only the first half of what is written.
type fullDisk struct{ disk.FS }

func (fullDisk) Create(string) (disk.File, error) { return nil, errNoSpace }

type fullFile struct{ disk.File }

func (f fullFile) Write(b []byte) (int, error) {
	n, _ := f.File.Write(b[:len(b)/2])
	return n, errNoSpace
}

// What is recorded after the disk was full is still known after a restart.
func TestIndexOnFullDisk(t *testing.T) {
	d := newDev(t, 1)
	d.edit("a", "one")
	s := d.Store
	d.write("a", "two")
	f, fs := s.journal.f, s.journal.disk
	s.journal.f, s.journal.disk = fullFile{f}, fullDisk{fs}
	if err := s.Scan(t.Context()); err == nil {
		t.Fatal("no error")
	}
	s.journal.f, s.journal.disk = f, fs
	d.scan()
	before, _ := s.Last("a")
	d.open(1)
	if after, _ := d.Last("a"); !after.equal(before) {
		t.Errorf("before the restart %+v, and then %+v", before, after)
	}
}
