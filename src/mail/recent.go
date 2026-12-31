package mail

import (
	"cmp"
	"iter"
	"slices"

	"personalsync/store"
)

// Item is a message in a folder.
type Item struct {
	Key string // its state file
	State
}

// List returns the messages in a folder, the latest first.
func List(files *store.Store, folder string) (list []Item) {
	for _, r := range files.List(states) {
		b, _, err := files.Read(r.Path)
		if err != nil {
			continue
		}
		if s, err := parseState(string(b)); err == nil && s.Folder == folder {
			list = append(list, Item{r.Path, s})
		}
	}
	slices.SortFunc(list, func(a, b Item) int {
		return cmp.Or(b.Received.Compare(a.Received), cmp.Compare(a.Key, b.Key))
	})
	return list
}

// StateOf reads what is known about a message here. key is its state file.
func StateOf(files *store.Store, key string) (State, store.Record, bool) {
	b, r, err := files.Read(key)
	if err != nil {
		return State{}, r, false
	}
	s, err := parseState(string(b))
	return s, r, err == nil
}

// Messages goes through all state files and the messages they are for.
func Messages(files *store.Store) iter.Seq2[string, string] {
	return func(yield func(key, message string) bool) {
		for _, r := range files.List(states) {
			if s, _, ok := StateOf(files, r.Path); ok && !yield(r.Path, s.Message) {
				return
			}
		}
	}
}

// Uses says what a folder is for.
func Uses(files *store.Store, name string) []string {
	b, _, err := files.Read(folderPath(name))
	if err != nil {
		return nil
	}
	f, _ := parseFolder(string(b))
	return f.Uses
}

// Content returns a message as it was received.
func Content(files *store.Store, message string) ([]byte, error) {
	b, _, err := files.Read(messagePath(message))
	return b, err
}
