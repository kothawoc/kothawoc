package app

import (
	"strings"

	"personalsync/store"
)

// always are the folders that the program itself needs everywhere.
func always(path string) bool {
	top, _, _ := strings.Cut(path, "/")
	switch top {
	case "calendars", "contacts", "mail", "outbox", "config", "secrets", "devices":
		return true
	}
	return false
}

// Skipped is what State shows about what is left out.
type Skipped struct {
	Folders []string `json:"folders"`
	Larger  int64    `json:"larger"`
	// Waiting is how many files are still here, as no other device has said
	// that it has them.
	Waiting int `json:"waiting"`
}

func (a *App) skipped() Skipped {
	k, n := a.files.Skip()
	if k.Folders == nil {
		k.Folders = []string{}
	}
	return Skipped{k.Folders, k.Larger, n}
}

// SetSkip changes what this device leaves out.
func (a *App) SetSkip(folders []string, larger int64) error {
	defer a.changed()
	return a.files.SetSkip(store.Skip{Folders: folders, Larger: larger})
}
