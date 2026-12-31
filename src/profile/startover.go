package profile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// StartOver prepares a new device in place of one whose key is lost. Nothing is
// deleted: what cannot be opened goes to a folder, whose path is returned.
// Synced files that are not encrypted stay, except passwords.
func StartOver(where Place) (aside string, err error) {
	p := &Profile{Dir: where.Data, State: where.State}
	free, err := p.lock()
	if err != nil {
		return "", err
	}
	defer free()
	if _, err := os.Lstat(p.path(vaultFile)); err != nil {
		return "", errors.New("this profile is not locked")
	}
	encrypted := p.Storage().Encrypted
	stamp := "locked-" + time.Now().Format("20060102-150405")
	move := func(dir, name string) error {
		to := filepath.Join(dir, stamp, name)
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(dir, name), to); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	plain := p.StorageFor(false)
	names := []string{plain.Index}
	if encrypted {
		names = []string{plain.Index, plain.Folder}
	} else {
		// The records and lists of the old device, and what is encrypted.
		for _, d := range []string{".sync", "devices", "people", "conversations", "groups", "secrets", filepath.Join(".conflicts", "secrets"), filepath.Join(".conflicts", "devices"), filepath.Join(".conflicts", "people"), filepath.Join(".conflicts", "conversations"), filepath.Join(".conflicts", "groups")} {
			names = append(names, filepath.Join(plain.Folder, d))
		}
	}
	list, err := os.ReadDir(p.Dir)
	if err != nil {
		return "", err
	}
	for _, e := range list {
		switch n := e.Name(); {
		case n == plain.Folder || n == plain.Index || n == lockFile || n == newLock || n == nameFile || n == vaultFile,
			strings.HasPrefix(n, "locked-"):
		default:
			names = append(names, n)
		}
	}
	for _, n := range names {
		if err := move(p.Dir, n); err != nil {
			return "", err
		}
	}
	if p.State != p.Dir { // logs, Tor's data and copies of the mail
		list, err := os.ReadDir(p.State)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		for _, e := range list {
			if n := e.Name(); n != "control" && !strings.HasPrefix(n, "locked-") {
				if err := move(p.State, n); err != nil {
					return "", err
				}
			}
		}
	}
	// Last, so that it stays locked if this was interrupted.
	return filepath.Join(p.Dir, stamp), move(p.Dir, vaultFile)
}
