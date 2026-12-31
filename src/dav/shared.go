package dav

import (
	"encoding/json"
	"errors"
	"net/http"
	"path"

	"github.com/emersion/go-webdav"

	"personalsync/store"
)

// SharedFile is in collections that somebody else shares with the user.
const SharedFile = "shared"

// Shared is what it says.
type Shared struct {
	From  string `json:"from"`  // the person
	ID    string `json:"id"`    // as the owner calls it
	Level string `json:"level"` // one of those below
}

const (
	Busy  = "busy" // a calendar with only the times
	Read  = "read"
	Full  = "full"  // the user can change it too
	Ended = "ended" // no longer shared: what is there is now the user's own
)

// SharedIn returns whose a collection is, if it is not the user's own.
func SharedIn(f *store.Store, dir string) (s Shared, ok bool) {
	b, _, err := f.Read(path.Join(dir, SharedFile))
	if err != nil {
		return s, false
	}
	if json.Unmarshal(b, &s) != nil {
		s.Level = Read // it is damaged, but not the user's
	}
	return s, true
}

// ReadOnly says whether the user cannot change what is in a collection.
func ReadOnly(f *store.Store, dir string) bool {
	s, ok := SharedIn(f, dir)
	return ok && s.Level != Full && s.Level != Ended
}

var errReadOnly = webdav.NewHTTPError(http.StatusForbidden, errors.New("it is shared to be read only"))

// ValidColor says whether a calendar can have that colour.
func ValidColor(s string) bool { return s == "" || validColor.MatchString(s) }

// own lists the stored collections that are not shared by somebody else.
func (s *Server) own(k kind) []string {
	var out []string
	for _, dir := range s.stored(k) {
		if _, shared := SharedIn(s.Store, dir); !shared {
			out = append(out, dir)
		}
	}
	return out
}
