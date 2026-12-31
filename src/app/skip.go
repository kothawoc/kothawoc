package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"personalsync/identity"
	"personalsync/link"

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
	Except  []string `json:"except"` // kept here all the same
	// Waiting is how many files are still here, as no other device has said
	// that it has them.
	Waiting int `json:"waiting"`
}

func (a *App) skipped() Skipped {
	k, n := a.files.Skip()
	if k.Folders == nil {
		k.Folders = []string{}
	}
	if k.Except == nil {
		k.Except = []string{}
	}
	return Skipped{k.Folders, k.Larger, k.Except, n}
}

// SetSkip changes what this device leaves out.
func (a *App) SetSkip(folders []string, larger int64) error {
	k, _ := a.files.Skip()
	k.Folders, k.Larger = folders, larger
	return a.setSkip(k)
}

func (a *App) setSkip(k store.Skip) error {
	defer a.changed()
	if k.Larger == 0 { // exceptions from nothing would be a surprise later
		k.Except = slices.DeleteFunc(k.Except, func(p string) bool {
			return !slices.ContainsFunc(k.Folders, func(f string) bool { return strings.HasPrefix(p, strings.Trim(f, "/")+"/") })
		})
	}
	return a.files.SetSkip(k)
}

// Want keeps a file or folder here that is left out otherwise, or no longer.
func (a *App) Want(name string, yes bool) error {
	name = strings.Trim(name, "/")
	k, _ := a.files.Skip()
	if i := slices.Index(k.Folders, name); yes && i >= 0 {
		k.Folders = slices.Delete(k.Folders, i, i+1)
		return a.setSkip(k)
	}
	had := slices.Contains(k.Except, name)
	k.Except = slices.DeleteFunc(k.Except, func(p string) bool { return p == name })
	if yes {
		k.Except = append(k.Except, name)
	} else if !had {
		return errors.New("that is not among the files to keep")
	}
	return a.setSkip(k)
}

// leftService lists files that the asking device leaves out. The request is a
// left, and the answer a list of store.Item.
const leftService = "left@personalsync.v1"

type left struct {
	Folder string     `json:"folder"`
	Skip   store.Skip `json:"skip"`
}

func (a *App) sendLeft(_ *link.Link, ch link.Channel, extra []byte) {
	var r left
	if json.Unmarshal(extra, &r) == nil {
		json.NewEncoder(ch).Encode(a.files.Left(r.Folder, r.Skip))
	}
}

// Elsewhere lists what is in a folder on the devices that are connected, and is
// left out here.
func (a *App) Elsewhere(folder string) ([]store.Item, error) {
	folder = strings.Trim(folder, "/")
	k, _ := a.files.Skip()
	b, err := json.Marshal(left{folder, k})
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	all, asked, answered := map[string]store.Item{}, map[identity.ID]bool{}, 0
	for _, l := range a.node.Links() {
		if asked[l.Peer] {
			continue
		}
		asked[l.Peer] = true
		wg.Go(func() {
			ch, err := a.node.Open(l.Peer, leftService, b)
			if err != nil {
				return
			}
			defer ch.Close()
			defer time.AfterFunc(30*time.Second, func() { ch.Close() }).Stop()
			var list []store.Item
			if json.NewDecoder(io.LimitReader(ch, 64<<20)).Decode(&list) != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			answered++
			for _, it := range list {
				if old, ok := all[it.Name]; !ok || it.Files > old.Files {
					all[it.Name] = it
				}
			}
		})
	}
	wg.Wait()
	if answered == 0 {
		return nil, errors.New("none of your other devices is connected now")
	}
	out := []store.Item{}
	for _, it := range all {
		if it.Folder || !a.files.Has(path.Join(folder, it.Name)) {
			out = append(out, it)
		}
	}
	slices.SortFunc(out, func(a, b store.Item) int {
		if a.Folder != b.Folder {
			if a.Folder {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Name, b.Name))
	})
	return out, nil
}
