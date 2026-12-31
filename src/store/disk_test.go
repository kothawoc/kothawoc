package store

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"personalsync/disk"
)

// Setting STORE_DISK=sealed runs every test in this package with encryption.
var (
	sealedDisk  = disk.Sealed{Key: bytes.Repeat([]byte{1}, 32)}.Open
	sealedLines = disk.Lines{Key: bytes.Repeat([]byte{2}, 32)}

	testDisk  disk.Opener = disk.Plain
	testLines disk.Lines
)

func TestMain(m *testing.M) {
	if os.Getenv("STORE_DISK") == "sealed" {
		testDisk, testLines = sealedDisk, sealedLines
	}
	os.Exit(m.Run())
}

// Nothing may get round the disk layer and leave content readable.
func TestNothingBypassesDisk(t *testing.T) {
	oldDisk, oldLines := testDisk, testLines
	testDisk, testLines = sealedDisk, sealedLines
	defer func() { testDisk, testLines = oldDisk, oldLines }()
	a, b := newDev(t, 1), newDev(t, 2)
	a.edit("private-name.txt", "private content")
	settleAll(t, a, b)
	a.edit("private-name.txt", "private content A")
	b.edit("private-name.txt", "private content B")
	settleAll(t, a, b)
	if got := same(t, a, b); len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	for _, d := range []*dev{a, b} {
		filepath.WalkDir(d.profile, func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() {
				if raw, _ := os.ReadFile(p); bytes.Contains(raw, []byte("private")) {
					t.Errorf("%s is readable", p)
				}
			}
			return err
		})
	}
}
