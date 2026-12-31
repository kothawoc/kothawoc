package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"personalsync/direct"
	"personalsync/identity"
	"personalsync/link"
)

// directService arranges a direct path for a screen that is being shown over Tor.
// Both users have to have switched that on, as each device learns the internet
// address of the other one.
const directService = "direct@personalsync.v1"

const directFile = "direct_paths" // a secret, as a server may need a password

// DirectChoice is what the user chose about direct paths.
type DirectChoice struct {
	On bool `json:"on"`
	direct.Settings
}

func (a *App) loadDirect() error {
	b, err := a.Profile.ReadSecret(directFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return json.Unmarshal(b, &a.direct)
}

// setDirect keeps the password if none is given for the same server.
func (a *App) setDirect(c DirectChoice) error {
	a.mu.Lock()
	if c.Password == "" && c.TURN == a.direct.TURN && c.User == a.direct.User {
		c.Password = a.direct.Password
	}
	a.mu.Unlock()
	if err := c.Check(); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := a.Profile.WriteSecret(directFile, b); err != nil {
		return err
	}
	a.mu.Lock()
	a.direct = c
	clear(a.noDirect)
	a.mu.Unlock()
	a.changed()
	return nil
}

// overTor says whether that is the only way there is to a device.
func (a *App) overTor(d identity.ID) bool {
	if a.o.DirectAlways {
		return true
	}
	for _, l := range append(a.node.Links(), a.node.Friends()...) {
		if l.Peer == d && l.Via != "tor" {
			return false
		}
	}
	return true
}

// wantsDirect says whether to look for a direct path to a device now.
func (a *App) wantsDirect(d identity.ID) bool {
	a.mu.Lock()
	yes := a.direct.On && time.Since(a.noDirect[d.Onion()]) > 10*time.Minute
	a.mu.Unlock()
	return yes && a.overTor(d)
}

func (a *App) setWay(id, way string) {
	a.mu.Lock()
	if w := a.watching; w != nil && w.ID == id {
		w.Way = way
	}
	a.mu.Unlock()
	a.changed()
}

// askDirect asks a device whose screen is seen for a direct path.
func (a *App) askDirect(ctx context.Context, d identity.ID) (*direct.Stream, error) {
	a.mu.Lock()
	s := a.direct.Settings
	a.mu.Unlock()
	ch, err := a.node.Open(d, directService, nil)
	if err != nil {
		return nil, err
	}
	defer ch.Close()
	defer context.AfterFunc(ctx, func() { ch.Close() })()
	first := make([]byte, 1)
	if _, err := io.ReadFull(ch, first); err != nil {
		return nil, err
	}
	if first[0] != 0 {
		rest, _ := io.ReadAll(io.LimitReader(ch, 300))
		return nil, errors.New(clean(string(first)+string(rest), 200, false))
	}
	return direct.Dial(ctx, ch, true, s)
}

func (a *App) receiveDirect(l *link.Link, ch link.Channel, _ []byte) {
	u, _, ok := a.screenUser(l.Peer)
	a.mu.Lock()
	shown := ok && a.goesOn(u.ID) && a.watchers[u.ID] != nil
	c := a.direct
	a.mu.Unlock()
	switch {
	case !shown:
		fmt.Fprint(ch, "the screen is not shown")
		return
	case !c.On:
		fmt.Fprint(ch, "direct paths are switched off there")
		return
	}
	if _, err := ch.Write([]byte{0}); err != nil {
		return
	}
	ctx, stop := context.WithCancel(a.ctx)
	defer stop()
	p, err := direct.Dial(ctx, ch, false, c.Settings)
	if err != nil {
		a.log.Info("no direct path for the screen", "device", l.Peer.Fingerprint(), "err", err)
		return
	}
	defer p.Close()
	defer context.AfterFunc(ctx, func() { p.Close() })()
	a.showTo(ctx, stop, u, l, p, nil, true)
}
