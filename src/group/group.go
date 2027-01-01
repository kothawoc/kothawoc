// Package group lets the devices of a group tell each other who else is in
// it. When a device is added or removed on one of them, that device writes a
// signed statement in the synced files. Each of the others acts on it when it
// arrives, whichever way it came.
package group

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"personalsync/identity"
	"personalsync/people"
	"personalsync/profile"
	"personalsync/store"
)

const (
	dir = "devices"
	// intro starts everything that is signed here, so that a signature cannot
	// be used for anything else.
	intro = "personalsync device statement v1\n"
)

// Statement says that a device is in the group, or no longer.
type Statement struct {
	Device  identity.ID `json:"device"`
	Name    string      `json:"name"`
	Removed bool        `json:"removed,omitempty"`
	Time    time.Time   `json:"time"`
	By      identity.ID `json:"by"`
}

type file struct {
	Statement string `json:"statement"` // as signed
	Signature []byte `json:"signature"`
}

func sign(key ed25519.PrivateKey, s Statement) ([]byte, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(file{string(b), ed25519.Sign(key, append([]byte(intro), b...))}, "", " ")
	return append(out, '\n'), err
}

func check(b []byte) (s Statement, err error) {
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return s, err
	}
	if err := json.Unmarshal([]byte(f.Statement), &s); err != nil {
		return s, err
	}
	if !ed25519.Verify(s.By[:], append([]byte(intro), f.Statement...), f.Signature) {
		return s, errors.New("wrong signature")
	}
	s.Name = profile.CleanName(s.Name)
	return s, nil
}

// Group keeps the list of trusted devices up to date.
type Group struct {
	Files   *store.Store
	Profile *profile.Profile
	Log     *slog.Logger
	// Changed, if set, is called after devices were added or removed.
	Changed func()
	// People has the statements of the user's identity; see identity.go. Without
	// it there is no identity.
	People *people.Directory

	pinning  sync.Mutex
	holding  sync.Mutex // for dropping
	dropping bool       // the key is about to be deleted here
}

// each device has a file of its own for each statement, so they never clash.
func name(s Statement) string {
	short := func(id identity.ID) string { return strings.TrimSuffix(id.Onion(), ".onion") }
	return path.Join(dir, short(s.Device), short(s.By)+".json")
}

// latest returns the statement that counts for each device. Only those by
// trusted devices and this one do.
func (g *Group) latest() map[identity.ID]Statement {
	out := map[identity.ID]Statement{}
	for _, r := range g.Files.List(dir) {
		b, _, err := g.Files.Read(r.Path)
		if err != nil {
			continue
		}
		s, err := check(b)
		if err != nil {
			g.Log.Warn("ignoring device statement", "path", r.Path, "err", err)
			continue
		}
		if s.By != g.Profile.ID && !g.Profile.Trusted(s.By) {
			continue
		}
		if old, ok := out[s.Device]; !ok || newer(s, old) {
			out[s.Device] = s
		}
	}
	return out
}

func newer(a, b Statement) bool {
	if c := a.Time.Compare(b.Time); c != 0 {
		return c > 0
	}
	if a.Removed != b.Removed {
		return a.Removed
	}
	return bytes.Compare(a.By[:], b.By[:]) > 0
}

// say writes a statement by this device.
func (g *Group) say(s Statement) error {
	s.By = g.Profile.ID
	b, err := sign(g.Profile.Key, s)
	if err != nil {
		return err
	}
	_, err = g.Files.Write(name(s), b, nil)
	return err
}

// now is later than what was said before, even if someone's clock is wrong.
func now(before Statement) time.Time {
	t := time.Now().UTC().Round(0)
	if !t.After(before.Time) {
		t = before.Time.Add(time.Nanosecond)
	}
	return t
}

// vouch makes sure that this device has said who is in the group. A new device
// at first only believes the one it was paired with.
//
// This is not news, so it does not get a new time. A device may have been
// removed elsewhere without this one having heard, and that must still count.
func (g *Group) vouch() error {
	peers, err := g.Profile.Peers()
	if err != nil {
		return err
	}
	peers = append(peers, profile.Peer{ID: g.Profile.ID, Name: g.Profile.Name()})
	latest := g.latest()
	for _, p := range peers {
		l, ok := latest[p.ID]
		if ok && l.Removed {
			continue
		}
		s := Statement{Device: p.ID, Name: p.Name, Time: time.Unix(1, 0).UTC(), By: g.Profile.ID}
		if ok {
			s.Time = l.Time
		}
		if b, _, err := g.Files.Read(name(s)); err == nil {
			if own, err := check(b); err == nil && !own.Removed {
				continue
			}
		}
		if err := g.say(s); err != nil {
			return err
		}
	}
	return nil
}

// Add trusts a device that was paired, and tells the others.
func (g *Group) Add(id identity.ID, called string) error {
	peers, err := g.Profile.Peers()
	if err != nil {
		return err
	}
	if err := g.Profile.Trust(profile.Peer{ID: id, Name: unique(called, peers)}); err != nil && !errors.Is(err, profile.ErrTrusted) {
		return err
	}
	// If this fails the devices are paired, only the others do not know yet.
	err = g.say(Statement{Device: id, Name: profile.CleanName(called), Time: now(g.latest()[id])})
	// Only a device with the identity key can do this. Elsewhere it is a request to one.
	err = errors.Join(err, g.certify(id, false))
	if err := errors.Join(err, g.vouch()); err != nil {
		g.Log.Error("cannot introduce the new device to the others", "err", err)
	}
	g.changed()
	return nil
}

// Remove stops trusting a device, here and on the others. It keeps what it
// already has.
func (g *Group) Remove(id identity.ID) error {
	if id == g.Profile.ID {
		return errors.New("a device cannot remove itself")
	}
	if !g.Profile.Trusted(id) {
		return errors.New("not a trusted device")
	}
	if _, ok := g.Person(); ok && !g.HasKey() {
		return ErrNoKey
	}
	// Those it introduced would otherwise not be known to later ones.
	if err := g.vouch(); err != nil {
		return err
	}
	if err := g.say(Statement{Device: id, Removed: true, Time: now(g.latest()[id])}); err != nil {
		return err
	}
	if err := g.certify(id, true); err != nil {
		return err
	}
	if err := g.Profile.Untrust(id); err != nil {
		return err
	}
	g.changed()
	return nil
}

func (g *Group) changed() {
	if g.Changed != nil {
		g.Changed()
	}
}

// Removed reports whether the group has removed this device.
func (g *Group) Removed() bool { return g.Gone(g.Profile.ID) }

// Gone reports whether the group has removed a device.
func (g *Group) Gone(id identity.ID) bool {
	if me, ok := g.me(); ok {
		return me.Statements[id].Removed
	}
	return g.latest()[id].Removed
}

// Apply does what statements by others say.
func (g *Group) Apply() error {
	if err := g.adopt(); err != nil {
		return err
	}
	if me, ok := g.me(); ok {
		return g.applyIdentity(me)
	}
	any := false
	defer func() {
		if any {
			g.changed()
		}
	}()
	for range 100 { // a new device can bring statements about others
		changed := false
		peers, err := g.Profile.Peers()
		if err != nil {
			return err
		}
		latest := g.latest()
		// Removals first, so that nothing more is taken from a removed device.
		order := make([]Statement, 0, len(latest))
		for _, s := range latest {
			order = append(order, s)
		}
		slices.SortFunc(order, func(a, b Statement) int {
			if a.Removed != b.Removed {
				if a.Removed {
					return -1
				}
				return 1
			}
			return cmp.Or(a.Time.Compare(b.Time), bytes.Compare(a.Device[:], b.Device[:]))
		})
		for _, s := range order {
			known := slices.ContainsFunc(peers, func(p profile.Peer) bool { return p.ID == s.Device })
			switch {
			case s.Device == g.Profile.ID || known != s.Removed:
				continue
			case s.Removed:
				err = g.Profile.Untrust(s.Device)
				g.Log.Warn("device removed", "device", s.Device.Fingerprint(), "by", s.By.Fingerprint())
			default:
				err = g.Profile.Trust(profile.Peer{ID: s.Device, Name: unique(s.Name, peers)})
				g.Log.Info("device added", "name", s.Name, "device", s.Device.Fingerprint(), "by", s.By.Fingerprint())
			}
			if err != nil {
				return fmt.Errorf("%s: %w", s.Device.Fingerprint(), err)
			}
			any, changed = true, true
			break // who is believed may have changed
		}
		if !changed {
			return nil
		}
	}
	return errors.New("devices keep changing")
}

// Run applies statements as they arrive, until ctx ends.
func (g *Group) Run(ctx context.Context) {
	var seen string
	for {
		changed := g.Files.Changed()
		now := g.state()
		if now != seen {
			if err := g.Apply(); err != nil && !errors.Is(err, fs.ErrNotExist) {
				g.Log.Error("cannot update the trusted devices", "err", err)
			}
			if err := g.keepCard(); err != nil && !errors.Is(err, fs.ErrNotExist) {
				g.Log.Error("cannot update the user's own card", "err", err)
			}
			seen = now
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
		select { // more often follows
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (g *Group) state() string {
	var b strings.Builder
	list := g.Files.List(dir)
	if g.People != nil {
		list = append(list, g.Files.List(people.Dir)...)
		if r, ok := g.Files.Stat(CardPath); ok {
			list = append(list, r)
		}
	}
	for _, r := range list {
		fmt.Fprintf(&b, "%s %x\n", r.Path, r.Hash)
	}
	return b.String()
}

// unique changes a name that another device already has.
func unique(name string, peers []profile.Peer) string {
	if name = profile.CleanName(name); name == "" {
		name = "device"
	}
	for i := 2; ; i++ {
		try := name
		if i > 2 {
			try = fmt.Sprintf("%s %d", name, i-1)
		}
		if !slices.ContainsFunc(peers, func(p profile.Peer) bool { return p.Name == try }) && try != "this" && try != "any" {
			return try
		}
	}
}
