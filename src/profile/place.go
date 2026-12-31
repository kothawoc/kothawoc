package profile

import (
	"errors"
	"os"
	"path/filepath"
)

// Place is where a profile keeps its files.
type Place struct {
	// Data has what cannot be made again: the key, the trusted devices and
	// the synced files. The records of what was synced are here too. If they
	// were kept apart and the files were lost, that would look as if the
	// user had deleted everything.
	Data string
	// State has logs, Tor's own data and the mail server's copy of the mail.
	State string
	// Runtime has the control socket.
	Runtime string
}

// At keeps everything in one folder, which can be moved as a whole.
func At(dir string) Place { return Place{dir, dir, dir} }

// Default follows the XDG Base Directory Specification.
func Default() (Place, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Place{}, errors.New("cannot find the home folder; choose a profile folder")
	}
	// The specification says to ignore relative paths.
	dir := func(name, or string) string {
		d := os.Getenv(name)
		if !filepath.IsAbs(d) {
			d = or
		}
		if d == "" {
			return ""
		}
		return filepath.Join(d, "personalsync", "default")
	}
	p := Place{
		Data:    dir("XDG_DATA_HOME", filepath.Join(home, ".local", "share")),
		State:   dir("XDG_STATE_HOME", filepath.Join(home, ".local", "state")),
		Runtime: dir("XDG_RUNTIME_DIR", ""),
	}
	if p.Runtime == "" { // not in a login session, such as a system service
		p.Runtime = p.State
	}
	return p, nil
}
