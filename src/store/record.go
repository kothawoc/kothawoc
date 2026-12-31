package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"personalsync/identity"
)

// Hash is the SHA-256 of a file's contents.
type Hash [sha256.Size]byte

func (h Hash) MarshalText() ([]byte, error) { return []byte(hex.EncodeToString(h[:])), nil }

func (h *Hash) UnmarshalText(b []byte) error {
	if len(b) != hex.EncodedLen(len(h)) {
		return errors.New("wrong hash length")
	}
	_, err := hex.Decode(h[:], b)
	return err
}

// Version counts the changes each device has made to a file. Comparing two
// versions shows whether one follows the other or both changed separately.
// A device's count only ever rises.
type Version map[identity.ID]uint64

// Record describes the current state of one file, including deleted ones.
type Record struct {
	Path    string  `json:"path"`
	Deleted bool    `json:"deleted,omitempty"`
	Hash    Hash    `json:"hash"`
	Size    int64   `json:"size"`
	Version Version `json:"version"`
	// Modified is when the content was changed, in milliseconds, and By is the
	// device that did it. They only decide between separate changes. Modified
	// always rises from one version to the next, even if a clock goes back.
	Modified int64       `json:"modified"`
	By       identity.ID `json:"by"`
}

// includes reports whether v has seen every change that w has.
func (v Version) includes(w Version) bool {
	for id, n := range w {
		if v[id] < n {
			return false
		}
	}
	return true
}

func join(v, w Version) Version {
	out := maps.Clone(v)
	for id, n := range w {
		out[id] = max(out[id], n)
	}
	return out
}

func (r Record) equal(q Record) bool {
	return r.Path == q.Path && r.Deleted == q.Deleted && r.Hash == q.Hash && r.Size == q.Size &&
		r.Modified == q.Modified && r.By == q.By && maps.Equal(r.Version, q.Version)
}

// beats orders separate changes to a file. An edit beats a deletion, then the
// latest wins. The rest only makes sure every device picks the same one.
func (r Record) beats(q Record) bool {
	if r.Deleted != q.Deleted {
		return !r.Deleted
	}
	if r.Modified != q.Modified {
		return r.Modified > q.Modified
	}
	if c := bytes.Compare(r.By[:], q.By[:]); c != 0 {
		return c > 0
	}
	return bytes.Compare(r.Hash[:], q.Hash[:]) > 0
}

// merge combines two records for one file. The result does not depend on the
// order, so all devices end up the same whatever route changes take. lost is
// set if content was replaced by a separate change and should be kept aside.
func merge(a, b Record) (result Record, lost *Record) {
	ab, ba := a.Version.includes(b.Version), b.Version.includes(a.Version)
	switch {
	case ab && !ba:
		return a, nil
	case ba && !ab:
		return b, nil
	}
	win, lose := a, b
	if b.beats(a) {
		win, lose = b, a
	}
	win.Version = join(a.Version, b.Version)
	if !win.Deleted && !lose.Deleted && win.Hash != lose.Hash {
		lost = &lose
	}
	return win, lost
}

// internal holds this program's own files inside the synced folder.
const internal = ".sync"

const maxPath = 1024

// checkPath accepts only plain relative paths that cannot leave the folder.
func checkPath(p string) error {
	bad := func(why string) error { return fmt.Errorf("path %q: %s", p, why) }
	switch {
	case p == "" || p == "." || len(p) > maxPath:
		return bad("empty or too long")
	case !utf8.ValidString(p):
		return bad("not valid text")
	case path.Clean(p) != p || !filepath.IsLocal(filepath.FromSlash(p)):
		return bad("not a plain relative path")
	case strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }):
		return bad("contains a character that is not allowed")
	}
	for part := range strings.SplitSeq(p, "/") {
		if len(part) > 255 {
			return bad("name too long")
		}
	}
	if first, _, _ := strings.Cut(p, "/"); strings.EqualFold(first, internal) {
		return bad("reserved")
	}
	return nil
}

func (r Record) check() error {
	if err := checkPath(r.Path); err != nil {
		return err
	}
	if len(r.Version) == 0 || r.Size < 0 || r.Deleted && (r.Size != 0 || r.Hash != Hash{}) {
		return fmt.Errorf("path %q: bad record", r.Path)
	}
	return nil
}
