package app

import (
	"errors"
	"slices"
	"time"

	"personalsync/identity"
	"personalsync/sound"
)

// mediaService tells a device what plays on this one, and lets it control that.
const mediaService = "media@personalsync.v1"

const (
	mostPlayers  = 8
	mostSpeakers = 16
	longestSong  = 1000 * 3600 // seconds
)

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
	CanSeek     bool   `json:"canSeek"`
	Position    int    `json:"position"`        // in the song, in seconds
	Length      int    `json:"length"`          // of it, or 0 if unknown
	Cover       string `json:"cover,omitempty"` // name of a picture, for thumbService
	// Art is the picture itself in base64, from what tells of the players here. It
	// goes no further.
	Art string `json:"art,omitempty"`
}

// moved gives the players as they are after some time, if nothing was done with
// them. So they need not be told of each second.
func moved(l []Player, d time.Duration) []Player {
	l = slices.Clone(l)
	for i := range l {
		if p := &l[i]; p.Playing && p.Length > 0 {
			p.Position = min(p.Length, p.Position+int(d.Round(time.Second)/time.Second))
		}
	}
	return l
}

// unmoved tells whether nothing was done with a player, apart from its playing.
func unmoved(x, y Player) bool {
	d := x.Position - y.Position
	x.Position = y.Position
	return x == y && d >= -2 && d <= 2
}

// tidy makes sure that what is told about a player can be shown.
func tidy(p *Player) {
	p.Name, p.Title, p.Artist, p.Album = clean(p.Name, 60, false), clean(p.Title, maxTitle, false), clean(p.Artist, maxTitle, false), clean(p.Album, maxTitle, false)
	p.Cover, p.Art = thumbName(p.Cover), ""
	p.Volume = max(-1, min(100, p.Volume))
	p.Length = max(0, min(longestSong, p.Length))
	p.Position = max(0, min(p.Length, p.Position))
	p.CanSeek = p.CanSeek && p.Length > 0
}

type mediaMessage struct {
	Players  []Player        `json:"players,omitempty"`
	Speakers []sound.Speaker `json:"speakers,omitempty"`
	// Or else, to control one:
	Do string `json:"do,omitempty"` // "play" (or pause), "next", "previous", "volume" or "seek" (to a second);
	// for a loudspeaker "speaker", "loud" or "silent", see sound.SetSpeaker
	Player string `json:"player,omitempty"` // or the loudspeaker
	Value  int    `json:"value,omitempty"`
}

// allowMedia lets a device see and control what plays here.
func (a *App) allowMedia(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if a.o.Media == nil && a.o.SetSpeaker == nil && yes {
		return errors.New("this device has no players that can be controlled")
	}
	err := a.change(func(r *rules) error { r.Media = listed(r.Media, id, yes); return nil })
	if err == nil {
		a.tellMedia(id)
	}
	return err
}

// mediaNow takes the list of what there is to play.
func (a *App) mediaNow(l []Player) {
	l = slices.Clone(l[:min(len(l), mostPlayers)])
	use := map[string][]byte{}
	for i := range l {
		l[i].Cover = a.thumb(l[i].Art, use)
		tidy(&l[i])
	}
	a.mu.Lock()
	same := slices.EqualFunc(l, moved(a.players, time.Since(a.playersAt)), unmoved)
	a.players, a.playersAt = l, time.Now()
	a.offerThumbs(use)
	to := slices.Clone(a.rules.Media)
	a.mu.Unlock()
	if !same {
		for _, id := range to {
			a.tellMedia(id)
		}
	}
}

// speakersNow takes the list of loudspeakers here.
func (a *App) speakersNow(l []sound.Speaker) {
	l = tidySpeakers(l)
	a.mu.Lock()
	same := slices.Equal(l, a.speakers)
	a.speakers = l
	to := slices.Clone(a.rules.Media)
	a.mu.Unlock()
	if !same {
		for _, id := range to {
			a.tellMedia(id)
		}
	}
}

func tidySpeakers(l []sound.Speaker) []sound.Speaker {
	l = slices.Clone(l[:min(len(l), mostSpeakers)])
	for i := range l {
		l[i].Name, l[i].Volume = clean(l[i].Name, 60, false), max(0, min(100, l[i].Volume))
	}
	return slices.DeleteFunc(l, func(s sound.Speaker) bool { return s.ID == "" || len(s.ID) > 300 })
}

func (a *App) tellMedia(id string) {
	d, err := identity.ParseOnion(id)
	if err != nil {
		return
	}
	a.soon("media "+id, func() {
		a.mu.Lock()
		var m mediaMessage
		if slices.Contains(a.rules.Media, id) {
			m.Players, m.Speakers = moved(a.players, time.Since(a.playersAt)), a.speakers
		}
		a.mu.Unlock()
		if err := a.tell(d, mediaService, m); err != nil && !errors.Is(err, errAway) {
			a.log.Info("players not shown", "device", d.Fingerprint(), "err", err)
		}
	})
}

func (a *App) receiveMedia(from identity.ID, m mediaMessage) error {
	id := from.Onion()
	if m.Do == "" {
		l := m.Players[:min(len(m.Players), mostPlayers)]
		for i := range l {
			tidy(&l[i])
		}
		a.mu.Lock()
		a.media[id], a.mediaAt[id], a.speakersOf[id] = l, time.Now(), tidySpeakers(m.Speakers)
		a.mu.Unlock()
		a.changed()
		return nil
	}
	a.mu.Lock()
	allowed := slices.Contains(a.rules.Media, id)
	speaker := slices.ContainsFunc(a.speakers, func(s sound.Speaker) bool { return s.ID == m.Player })
	i := slices.IndexFunc(a.players, func(p Player) bool { return p.ID == m.Player })
	most := 100
	if i >= 0 && m.Do == "seek" {
		if most = a.players[i].Length; !a.players[i].CanSeek {
			most = -1
		}
	}
	a.mu.Unlock()
	forSpeaker := slices.Contains([]string{"speaker", "loud", "silent"}, m.Do)
	switch {
	case !allowed || a.o.Media == nil && !forSpeaker || a.o.SetSpeaker == nil && forSpeaker:
		return errors.New("it has to be allowed there first, in what it shows about this device")
	case forSpeaker && !speaker:
		return errors.New("that loudspeaker is gone")
	case forSpeaker && (m.Value < 0 || m.Value > 100):
		return errors.New("not understood")
	case forSpeaker:
		return a.o.SetSpeaker(m.Player, m.Do, m.Value)
	case i < 0:
		return errors.New("that player is gone")
	case !slices.Contains([]string{"play", "next", "previous", "volume", "seek"}, m.Do) || m.Value < 0 || m.Value > most:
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
