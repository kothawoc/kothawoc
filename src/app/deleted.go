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

// A device only has the files that others deleted, as its own are gone at
// once. So all devices are asked, for the list and to bring one back.
const (
	deletedService = "deleted@personalsync.v1" // answers a list of store.Deleted
	restoreService = "restore@personalsync.v1" // the request is a path; answers "ok" or why not
)

// trash picks what can be brought back: all but mail, which has a folder for
// that, and the program's own files.
func trash(p string) bool {
	return !always(p) || strings.HasPrefix(p, "calendars/") || strings.HasPrefix(p, "contacts/")
}

func (a *App) sendDeleted(_ *link.Link, ch link.Channel, _ []byte) {
	json.NewEncoder(ch).Encode(a.files.Deleted())
}

func (a *App) receiveRestore(_ *link.Link, ch link.Channel, extra []byte) {
	if err := a.files.Restore(string(extra)); err != nil {
		fmt.Fprint(ch, err)
		return
	}
	fmt.Fprint(ch, "ok")
}

// askAll opens a service on each connected device, all at the same time.
func (a *App) askAll(service string, request []byte, answer func(identity.ID, io.Reader)) {
	var wg sync.WaitGroup
	var asked []identity.ID
	for _, l := range a.node.Links() {
		if slices.Contains(asked, l.Peer) {
			continue
		}
		asked = append(asked, l.Peer)
		wg.Go(func() {
			ch, err := a.node.Open(l.Peer, service, request)
			if err != nil {
				return
			}
			defer ch.Close()
			defer time.AfterFunc(30*time.Second, func() { ch.Close() }).Stop()
			answer(l.Peer, io.LimitReader(ch, 64<<20))
		})
	}
	wg.Wait()
}

// Deleted lists what this device or a connected one can bring back.
func (a *App) Deleted() []store.Deleted {
	all := map[string]store.Deleted{}
	add := func(list []store.Deleted) {
		for _, d := range list {
			// It may be back here already, or be news.
			if old, ok := all[d.Path]; !a.files.Has(d.Path) && (!ok || d.Time.Before(old.Time)) {
				all[d.Path] = d
			}
		}
	}
	add(a.files.Deleted())
	var mu sync.Mutex
	a.askAll(deletedService, nil, func(_ identity.ID, r io.Reader) {
		var list []store.Deleted
		if json.NewDecoder(r).Decode(&list) == nil {
			mu.Lock()
			defer mu.Unlock()
			add(list)
		}
	})
	out := []store.Deleted{}
	for _, d := range all {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b store.Deleted) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out
}

// Restore brings a file back here, or lets another device do it. All get it then.
func (a *App) Restore(p string) error {
	err := a.files.Restore(p)
	if !errors.Is(err, store.ErrGone) {
		return err
	}
	for _, d := range a.devices()[1:] {
		done := false
		ch, oerr := a.node.Open(d, restoreService, []byte(p))
		if oerr != nil {
			continue
		}
		stop := time.AfterFunc(30*time.Second, func() { ch.Close() })
		b, _ := io.ReadAll(io.LimitReader(ch, 1000))
		done = string(b) == "ok"
		stop.Stop()
		ch.Close()
		if done {
			return nil
		}
	}
	return errors.New("none of the connected devices has that file any more")
}
