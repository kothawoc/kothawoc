package app

import (
	"errors"
	"slices"

	"personalsync/identity"
)

// mediaService tells a device what plays on this one, and lets it control that.
const mediaService = "media@personalsync.v1"

const mostPlayers = 8

// Player is a program that plays music or videos.
type Player struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	Playing     bool   `json:"playing"`
	CanNext     bool   `json:"canNext"`
	CanPrevious bool   `json:"canPrevious"`
	Volume      int    `json:"volume"` // in percent, or -1 if unknown
}

type mediaMessage struct {
	Players []Player `json:"players,omitempty"`
	// Or else, to control one:
	Do     string `json:"do,omitempty"` // "play" (or pause), "next", "previous" or "volume"
	Player string `json:"player,omitempty"`
	Value  int    `json:"value,omitempty"`
}

// allowMedia lets a device see and control what plays here.
func (a *App) allowMedia(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if a.o.Media == nil && yes {
		return errors.New("this device has no players that can be controlled")
	}
	err := a.change(func(r *rules) error {
		r.Media = slices.DeleteFunc(r.Media, func(x string) bool { return x == id })
		if yes {
			r.Media = append(r.Media, id)
		}
		return nil
	})
	if err == nil {
		a.tellMedia(id)
	}
	return err
}

// mediaNow takes the list of what there is to play.
func (a *App) mediaNow(l []Player) {
	l = slices.Clone(l[:min(len(l), mostPlayers)])
	for i := range l {
		p := &l[i]
		p.Name, p.Title, p.Artist, p.Album = clean(p.Name, 60, false), clean(p.Title, maxTitle, false), clean(p.Artist, maxTitle, false), clean(p.Album, maxTitle, false)
	}
	a.mu.Lock()
	same := slices.Equal(l, a.players)
	a.players = l
	to := slices.Clone(a.rules.Media)
	a.mu.Unlock()
	if !same {
		for _, id := range to {
			a.tellMedia(id)
		}
	}
}

func (a *App) tellMedia(id string) {
	d, err := identity.ParseOnion(id)
	if err != nil {
		return
	}
	a.soon("media "+id, func() {
		a.mu.Lock()
		var l []Player
		if slices.Contains(a.rules.Media, id) {
			l = a.players
		}
		a.mu.Unlock()
		if err := a.tell(d, mediaService, mediaMessage{Players: l}); err != nil && !errors.Is(err, errAway) {
			a.log.Info("players not shown", "device", d.Fingerprint(), "err", err)
		}
	})
}

func (a *App) receiveMedia(from identity.ID, m mediaMessage) error {
	id := from.Onion()
	if m.Do == "" {
		l := m.Players[:min(len(m.Players), mostPlayers)]
		for i := range l {
			p := &l[i]
			p.Name, p.Title, p.Artist, p.Album = clean(p.Name, 60, false), clean(p.Title, maxTitle, false), clean(p.Artist, maxTitle, false), clean(p.Album, maxTitle, false)
			p.Volume = max(-1, min(100, p.Volume))
		}
		a.mu.Lock()
		a.media[id] = l
		a.mu.Unlock()
		a.changed()
		return nil
	}
	a.mu.Lock()
	allowed := slices.Contains(a.rules.Media, id)
	known := slices.ContainsFunc(a.players, func(p Player) bool { return p.ID == m.Player })
	a.mu.Unlock()
	switch {
	case !allowed || a.o.Media == nil:
		return errors.New("it has to be allowed there first, in what it shows about this device")
	case !known:
		return errors.New("that player is gone")
	case !slices.Contains([]string{"play", "next", "previous", "volume"}, m.Do) || m.Value < 0 || m.Value > 100:
		return errors.New("not understood")
	}
	return a.o.Media(m.Player, m.Do, m.Value)
}

// mediaDo controls a player on another device.
func (a *App) mediaDo(id, player, action string, value int) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if action == "" {
		return errors.New("not understood")
	}
	d, _ := identity.ParseOnion(id)
	return a.named(d, a.tell(d, mediaService, mediaMessage{Do: action, Player: player, Value: value}))
}

// again is for work that is under way.
type again struct{ wanted bool }

// soon does something in the background. Things with the same key are done one
// after the other, and what was asked for several times meanwhile only once.
func (a *App) soon(key string, f func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if x := a.doing[key]; x != nil {
		x.wanted = true
		return
	}
	x := &again{true}
	a.doing[key] = x
	a.wg.Go(func() {
		for {
			a.mu.Lock()
			if !x.wanted || a.ctx.Err() != nil {
				delete(a.doing, key)
				a.mu.Unlock()
				return
			}
			x.wanted = false
			a.mu.Unlock()
			f()
		}
	})
}

func (a *App) allowsMedia(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.rules.Media, id)
}
