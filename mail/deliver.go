package mail

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"selfgroup/store"
)

// Incoming names a message from an account elsewhere. It is the same on every
// device, whatever numbers the other server uses. source is the account and
// folder there. Headers include when and how a message was delivered, so no
// two messages have the same.
func Incoming(source string, header []byte) (key string) {
	header = bytes.ReplaceAll(header, []byte("\r\n"), []byte("\n"))
	if i := bytes.Index(header, []byte("\n\n")); i >= 0 {
		header = header[:i]
	}
	header = bytes.TrimRight(header, "\n")
	return fmt.Sprintf("%s/in-%s.json", states, hash(slices.Concat([]byte(source), []byte{0}, header))[:32])
}

// Deliver adds a message from elsewhere. key is from Incoming. All else but the
// flags must be the same on every device. It does nothing and reports false if
// any device this one has heard from already had the message, also if it was
// deleted since.
func Deliver(files *store.Store, key string, content []byte, s State) (bool, error) {
	if files.Known(key) {
		return false, nil
	}
	s.Message = hash(content)
	flags := s.Flags
	s.Flags = nil
	p := messagePath(s.Message)
	if _, err := files.Import(p, content, s.Received); err != nil {
		return false, err
	}
	if _, ok := files.Stat(p); !ok { // the same message was here before, and deleted
		if _, err := files.Write(p, content, nil); err != nil {
			return false, err
		}
	}
	added, err := files.Import(key, []byte(s.encode()), s.Received)
	if err != nil || !added {
		return false, err
	}
	flags = slices.DeleteFunc(lower(flags), func(f string) bool {
		return !slices.Contains([]string{`\seen`, `\answered`, `\flagged`, `\draft`, `$forwarded`}, f)
	})
	if len(flags) == 0 {
		return true, nil
	}
	// Flags can differ by when a device looks, so they are a change of their own.
	before := s.encode()
	s.Flags = flags
	_, err = files.Write(key, []byte(s.encode()), func(r *store.Record) error {
		if r == nil || r.Size != int64(len(before)) {
			return errChanged
		}
		return nil
	})
	if errors.Is(err, errChanged) {
		err = nil
	}
	return true, err
}

var errChanged = errors.New("already changed")

// CheckFolder makes sure that a name can be used for a local folder.
func CheckFolder(name string) error {
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("folder name %q cannot be used", name)
		}
	}
	if strings.HasPrefix(name, "#") || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) ||
		strings.EqualFold(name, "inbox") && name != "Inbox" {
		return fmt.Errorf("folder name %q cannot be used", name)
	}
	return nil
}
