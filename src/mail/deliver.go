package mail

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"personalsync/store"
)

// Incoming names a message from an account elsewhere. It is the same on every
// device, whatever numbers the other server uses. source is the account and
// folder there. Headers include when and how a message was delivered, so no
// two messages have the same.
func Incoming(source string, header []byte) (key string) {
	return fmt.Sprintf("%s/in-%s.json", states, hash(slices.Concat([]byte(source), []byte{0}, trimHeader(header)))[:32])
}

// HeaderHash is for comparing headers.
func HeaderHash(header []byte) string { return hash(trimHeader(header))[:16] }

func trimHeader(header []byte) []byte {
	header = bytes.ReplaceAll(header, []byte("\r\n"), []byte("\n"))
	if i := bytes.Index(header, []byte("\n\n")); i >= 0 {
		header = header[:i]
	}
	return bytes.TrimRight(header, "\n")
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
	return true, setFlags(files, key, append(elsewhere(flags), s.Tags...))
}

// Never makes sure that a message is not delivered from a place, as it is here
// already. key and s are as for Deliver there.
func Never(files *store.Store, key string, s State) error {
	s.Flags = nil
	if files.Known(key) {
		return nil
	}
	if _, err := files.Import(key, []byte(s.encode()), s.Received); err != nil {
		return err
	}
	if err := files.Remove(key, nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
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

// Mark sets the flags that a delivered message has elsewhere, unless it was
// changed since it was delivered. Deliver does this too, but the program may be
// stopped before it can. So it has to be called for messages that are known.
func Mark(files *store.Store, key string, flags []string) error {
	return setFlags(files, key, elsewhere(flags))
}

// elsewhere leaves only flags that may come from a provider.
func elsewhere(flags []string) []string {
	return slices.DeleteFunc(lower(flags), func(f string) bool {
		return !slices.Contains([]string{`\seen`, `\answered`, `\flagged`, `\draft`, `$forwarded`}, f)
	})
}

func setFlags(files *store.Store, key string, flags []string) error {
	if len(flags) == 0 {
		return nil
	}
	b, r, err := files.Read(key)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !r.Imported() {
		return nil
	}
	if err != nil {
		return err
	}
	s, err := parseState(string(b))
	if err != nil {
		return err
	}
	// Flags can differ by when a device looks, so they are a change of their own.
	s.Flags = sorted(flags)
	_, err = files.Write(key, []byte(s.encode()), func(r *store.Record) error {
		if r == nil || !r.Imported() {
			return errChanged
		}
		return nil
	})
	if errors.Is(err, errChanged) {
		return nil
	}
	return err
}
