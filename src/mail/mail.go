// Package mail keeps mail as synced files, and keeps a local mail server in
// step with them.
//
// The files are the truth. The mail server's own store, whatever kind it is,
// is a copy that can be deleted and is then filled again from the files. This
// package only knows it through the Server interface.
//
// Below the root folder:
//
//	messages/<xx>/<hash>.eml  a message as received; never changes
//	state/<id>.json           which folder it is in, and its flags
//	folders/<id>.json         a folder; the id follows from the name
package mail

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// Root is the folder with the user's mail.
const Root = "mail/main"

// What a folder can be used for.
const (
	Archive = "archive"
	Drafts  = "drafts"
	Junk    = "junk"
	Sent    = "sent"
	Trash   = "trash"
)

// Folder is a mail folder. Names use "/" between levels. The one for new mail
// is always called "Inbox".
type Folder struct {
	Name string   `json:"name"`
	Uses []string `json:"uses,omitempty"`
	// Hidden is set if the user has unsubscribed. Many programs do not show it then.
	Hidden bool `json:"hidden,omitempty"`
}

// State is what can change about a message.
type State struct {
	Message  string    `json:"message"` // hash of the content
	Folder   string    `json:"folder"`
	Flags    []string  `json:"flags,omitempty"` // as in IMAP, in lower case
	Received time.Time `json:"received"`
	Tags     []string  `json:"-"` // for Deliver, which adds them to the flags
}

// Tags for mail whose signature was checked when it came.
const (
	TagSigned     = "signed"     // by the contact it is from, or a device of the user
	TagSuspicious = "suspicious" // by somebody else than the contact it says it is from
)

func (f Folder) encode() string {
	f.Uses = sorted(f.Uses)
	return encode(f)
}

func (s State) encode() string {
	s.Flags, s.Received = lower(s.Flags), s.Received.UTC()
	return encode(s)
}

func encode(v any) string {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		panic(err) // only plain values
	}
	return string(b) + "\n"
}

func sorted(l []string) []string {
	l = slices.Clone(l)
	slices.Sort(l)
	return slices.Compact(l)
}

// lower makes flags comparable. IMAP ignores their case.
func lower(l []string) []string {
	l = slices.Clone(l)
	for i := range l {
		l[i] = strings.ToLower(l[i])
	}
	return sorted(l)
}

func parseState(b string) (s State, err error) {
	if err = json.Unmarshal([]byte(b), &s); err != nil {
		return s, err
	}
	if h, err := hex.DecodeString(s.Message); err != nil || len(h) != sha256.Size || s.Folder == "" {
		return s, errors.New("incomplete message state")
	}
	s.Flags = lower(s.Flags)
	return s, nil
}

func parseFolder(b string) (f Folder, err error) {
	if err = json.Unmarshal([]byte(b), &f); err == nil && f.Name == "" {
		err = errors.New("folder without a name")
	}
	return f, err
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

const (
	messages = Root + "/messages"
	states   = Root + "/state"
	folders  = Root + "/folders"
)

func messagePath(hash string) string { return path.Join(messages, hash[:2], hash+".eml") }
func folderPath(name string) string {
	return path.Join(folders, hash([]byte(name))[:32]+".json")
}

func below(p, dir string) bool { return strings.HasPrefix(p, dir+"/") }

// Merger combines separate changes to message states and folders. It is for
// store.Options.
type Merger struct{}

func (Merger) Handles(p string) bool { return below(p, states) || below(p, folders) }

func (Merger) Merge(p string, base, win, lose []byte) ([]byte, bool, error) {
	if below(p, folders) {
		b, w, l, err := parse3(parseFolder, base, win, lose)
		return []byte(mergeFolder(b, w, l).encode()), true, err
	}
	b, w, l, err := parse3(parseState, base, win, lose)
	if err == nil && (base != nil && b.Message != w.Message || w.Message != l.Message) {
		err = fmt.Errorf("not the same message")
	}
	return []byte(mergeState(b, w, l).encode()), true, err
}

func parse3[T any](parse func(string) (T, error), base, win, lose []byte) (b, w, l T, err error) {
	var e1 error
	if base != nil { // otherwise b is empty, and what either has is kept
		b, e1 = parse(string(base))
	}
	w, e2 := parse(string(win))
	l, e3 := parse(string(lose))
	return b, w, l, errors.Join(e1, e2, e3)
}

func mergeState(base, win, lose State) State {
	if win.Folder == base.Folder {
		win.Folder = lose.Folder
	}
	win.Flags = mergeSet(base.Flags, win.Flags, lose.Flags)
	return win
}

func mergeFolder(base, win, lose Folder) Folder {
	win.Uses = mergeSet(base.Uses, win.Uses, lose.Uses)
	if win.Hidden == base.Hidden {
		win.Hidden = lose.Hidden
	}
	return win
}

// mergeSet applies what either side added or took away.
func mergeSet(base, a, b []string) []string {
	var out []string
	for _, v := range sorted(slices.Concat(a, b)) {
		if slices.Contains(a, v) && slices.Contains(b, v) || !slices.Contains(base, v) {
			out = append(out, v)
		}
	}
	return out
}
