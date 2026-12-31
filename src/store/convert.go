package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"personalsync/disk"
)

// IsIndex tells the index from other files in its folder.
func IsIndex(name string) bool { return strings.HasPrefix(name, indexFile) }

// ConvertIndex copies the index of a store that is closed, encrypted
// differently. The files must keep their sizes and times.
func ConvertIndex(from, to string, a, b disk.Lines) error {
	in, err := os.ReadFile(filepath.Join(from, indexFile))
	if err != nil {
		return err
	}
	var out bytes.Buffer
	for l := range bytes.Lines(in) {
		plain, err := a.Open(bytes.TrimSuffix(l, []byte("\n")))
		if err != nil {
			continue // damaged, as loadJournal does
		}
		c, err := b.Seal(plain)
		if err != nil {
			return err
		}
		out.Write(append(c, '\n'))
	}
	f, err := os.OpenFile(filepath.Join(to, indexFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(out.Bytes())
	return errors.Join(err, f.Sync(), f.Close())
}
