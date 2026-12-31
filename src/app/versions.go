package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/store"
)

// versionService answers the earlier versions of files that a device has, a list
// of store.Older. If the request is one of them, it makes the file that again, and
// answers "ok" or why not. Each device has others, as each only has what was
// replaced there.
const versionService = "versions@personalsync.v1"

// OldVersion can be had back from a device.
type OldVersion struct {
	store.Older
	Device string `json:"device"` // its ID, or "" for this one
	Name   string `json:"name"`
}

func (a *App) receiveVersions(_ *link.Link, ch link.Channel, extra []byte) {
	if len(extra) == 0 {
		json.NewEncoder(ch).Encode(a.files.Versions())
		return
	}
	var v store.Older
	err := json.Unmarshal(extra, &v)
	if err == nil {
		err = a.files.RestoreVersion(v.Path, v.Time)
	}
	if err != nil {
		fmt.Fprint(ch, clean(err.Error(), 300, false))
		return
	}
	fmt.Fprint(ch, "ok")
}

// Versions lists what this device and the connected ones have. The latest is first.
func (a *App) Versions() []OldVersion {
	var mu sync.Mutex
	out := []OldVersion{}
	for _, v := range a.files.Versions() {
		out = append(out, OldVersion{v, "", a.Profile.Name()})
	}
	a.askAll(versionService, nil, func(d identity.ID, r io.Reader) {
		var list []store.Older
		if json.NewDecoder(r).Decode(&list) != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, v := range list {
			out = append(out, OldVersion{v, d.Onion(), DeviceName(a.Profile, d)})
		}
	})
	slices.SortFunc(out, func(x, y OldVersion) int {
		if c := y.Time.Compare(x.Time); c != 0 {
			return c
		}
		return strings.Compare(x.Path, y.Path)
	})
	// Several devices got the same change, about the same time.
	last := map[string]OldVersion{}
	return slices.DeleteFunc(out, func(v OldVersion) bool {
		l, ok := last[v.Path]
		if ok && l.Size == v.Size && l.Device != v.Device && l.Time.Sub(v.Time) < 2*time.Minute {
			return true
		}
		last[v.Path] = v
		return false
	})
}

// RestoreVersion lets the device that has a version bring it back.
func (a *App) RestoreVersion(v OldVersion) error {
	if v.Device == "" {
		return a.files.RestoreVersion(v.Path, v.Time)
	}
	if err := a.trusted(v.Device); err != nil {
		return err
	}
	d, _ := identity.ParseOnion(v.Device)
	b, err := json.Marshal(v.Older)
	if err != nil {
		return err
	}
	ch, err := a.node.Open(d, versionService, b)
	if errors.Is(err, link.ErrNotLinked) {
		return fmt.Errorf("%s is not connected", DeviceName(a.Profile, d))
	}
	if err != nil {
		return err
	}
	defer ch.Close()
	defer time.AfterFunc(time.Minute, func() { ch.Close() }).Stop()
	answer, err := io.ReadAll(io.LimitReader(ch, 1000))
	if s := string(answer); s != "ok" {
		return errors.Join(errorOf(clean(s, 300, false)), err)
	}
	return nil
}
