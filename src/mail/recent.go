package mail

import (
	"cmp"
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
