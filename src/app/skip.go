package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/link"

	"personalsync/store"
)

// always are the folders that the program itself needs everywhere.
func always(path string) bool {
	top, _, _ := strings.Cut(path, "/")
	switch top {
	case "calendars", "contacts", "mail", "outbox", "config", "secrets", "devices", "people", "conversations", "groups":
		return true
	}
	return false
}

// Skipped is what State shows about what is left out.
type Skipped struct {
	Folders []string `json:"folders"`
	Files   []string `json:"files"` // single ones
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
	if k.Files == nil {
		k.Files = []string{}
	}
	if k.Except == nil {
		k.Except = []string{}
	}
	return Skipped{k.Folders, k.Files, k.Larger, k.Except, n}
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
	err := a.files.SetSkip(k)
	if err == nil {
		for _, l := range a.node.Links() {
			a.learnLeft(l.Peer, true)
		}
	}
	return err
}

// Want keeps a file or folder here that is left out otherwise, or no longer. A single
// file is removed here then, once another device has it.
func (a *App) Want(name string, yes bool) error {
	name = strings.Trim(name, "/")
	k, _ := a.files.Skip()
	if i := slices.Index(k.Folders, name); yes && i >= 0 {
		k.Folders = slices.Delete(k.Folders, i, i+1)
		return a.setSkip(k)
	}
	is := func(p string) bool { return p == name }
	had := slices.Contains(k.Except, name)
	k.Except, k.Files = slices.DeleteFunc(k.Except, is), slices.DeleteFunc(k.Files, is)
	switch {
	case yes:
		k.Except = append(k.Except, name)
	case a.files.Has(name):
		if always(name) {
			return errors.New("that is needed on all devices")
		}
		k.Files = append(k.Files, name)
	case !had:
		return errors.New("there is no such file here")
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

// leftAllService is the same for all folders at once, to be remembered for when the
// device is away.
const leftAllService = "leftall@personalsync.v1"

const mostLeft = 50_000

func (a *App) sendLeftAll(_ *link.Link, ch link.Channel, extra []byte) {
	var r left
	if json.Unmarshal(extra, &r) == nil {
		json.NewEncoder(ch).Encode(a.files.LeftAll(r.Skip, mostLeft))
	}
}

// leftAfresh is how old the remembered list of a device may be.
const leftAfresh = time.Hour

// learnLeft remembers what a device has and this one leaves out.
func (a *App) learnLeft(d identity.ID, now bool) {
	a.mu.Lock()
	old := now || time.Since(a.leftAt[d]) > leftAfresh
	a.mu.Unlock()
	k, _ := a.files.Skip()
	if !old || k.Larger == 0 && len(k.Folders)+len(k.Files) == 0 {
		return
	}
	a.soon("left "+d.Onion(), func() {
		k, _ := a.files.Skip()
		b, err := json.Marshal(left{Skip: k})
		if err != nil {
			return
		}
		ch, err := a.node.Open(d, leftAllService, b)
		if err != nil {
			return // away, or an older version
		}
		defer ch.Close()
		defer time.AfterFunc(time.Minute, func() { ch.Close() }).Stop()
		var list []store.Item
		if json.NewDecoder(io.LimitReader(ch, 64<<20)).Decode(&list) != nil {
			return
		}
		if b, err = json.Marshal(list); err == nil {
			err = a.leftDisk(func(f disk.FS) error { return disk.Put(f, ".", leftFile(d), b) })
		}
		if err != nil {
			a.log.Warn("cannot remember what a device has", "err", err)
			return
		}
		a.mu.Lock()
		a.leftAt[d] = time.Now()
		a.mu.Unlock()
	})
}

func leftFile(d identity.ID) string { return "elsewhere-" + d.Onion() + ".json" }

func (a *App) leftDisk(f func(disk.FS) error) error {
	st := a.Profile.Storage()
	d, err := st.IndexDisk(filepath.Join(a.Profile.Dir, st.Index))
	if err != nil {
		return err
	}
	defer d.Close()
	return f(d)
}

// ElsewhereItem is a file or folder that is left out here.
type ElsewhereItem struct {
	store.Item
	// Away is the device that had it, if none that is connected has.
	Away string `json:"away,omitempty"`
}

// Elsewhere lists what is in a folder on other devices, and is left out here. For
// those that are not connected that is what they had the last time.
func (a *App) Elsewhere(folder string) ([]ElsewhereItem, error) {
	folder = strings.Trim(folder, "/")
	k, _ := a.files.Skip()
	b, err := json.Marshal(left{folder, k})
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	all, answered := map[string]ElsewhereItem{}, map[identity.ID]bool{}
	add := func(list []store.Item, away string) {
		for _, it := range list {
			old, ok := all[it.Name]
			if !ok || it.Files > old.Files && old.Away == away {
				all[it.Name] = ElsewhereItem{it, away}
			}
		}
	}
	a.askAll(leftService, b, func(d identity.ID, r io.Reader) {
		var list []store.Item
		if json.NewDecoder(r).Decode(&list) != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		answered[d] = true
		add(list, "")
	})
	known := len(answered) > 0
	peers, err := a.Profile.Peers()
	if err != nil {
		return nil, err
	}
	for _, p := range peers {
		if answered[p.ID] {
			a.learnLeft(p.ID, false)
			continue
		}
		list, ok := a.lastLeft(p.ID, folder, k)
		known = known || ok
		add(list, DeviceName(a.Profile, p.ID))
	}
	if !known {
		return nil, errors.New("none of your other devices is connected now")
	}
	out := []ElsewhereItem{}
	for _, it := range all {
		if it.Folder || !a.files.Has(path.Join(folder, it.Name)) {
			out = append(out, it)
		}
	}
	slices.SortFunc(out, func(a, b ElsewhereItem) int {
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

// lastLeft is what a device had in a folder the last time that it was connected.
func (a *App) lastLeft(d identity.ID, folder string, k store.Skip) (out []store.Item, known bool) {
	var list []store.Item
	if a.leftDisk(func(f disk.FS) error {
		b, err := disk.ReadFile(f, leftFile(d))
		if err == nil {
			err = json.Unmarshal(b, &list)
		}
		return err
	}) != nil {
		return nil, false
	}
	if folder != "" {
		folder += "/"
	}
	all := map[string]store.Item{}
	for _, it := range list {
		rest, ok := strings.CutPrefix(it.Name, folder)
		if !ok || !k.Out(it.Name, it.Bytes) || a.files.Has(it.Name) {
			continue
		}
		name, _, inner := strings.Cut(rest, "/")
		x := all[name]
		all[name] = store.Item{Name: name, Folder: inner, Usage: store.Usage{Files: x.Files + 1, Bytes: x.Bytes + it.Bytes}}
	}
	return slices.Collect(maps.Values(all)), true
}
