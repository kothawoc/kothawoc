// Package media controls the media players of a Linux desktop: all those that
// follow the MPRIS standard, which music players, video players and browsers do.
package media

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"personalsync/app"
	"personalsync/vault"
)

const (
	prefix  = "org.mpris.MediaPlayer2."
	path    = "/org/mpris/MediaPlayer2"
	root    = "org.mpris.MediaPlayer2"
	player  = root + ".Player"
	proxies = prefix + "playerctld" // it only repeats another one
	timeout = 2 * time.Second
)

// Possible tells whether there is a desktop.
func Possible() bool { return vault.HasSession() }

// Watch tells what players there are, and each time that something about them
// changes.
func Watch(ctx context.Context, changed func([]app.Player)) {
	for ctx.Err() == nil {
		watch(ctx, changed)
		changed(nil)
		select { // the desktop may come later
		case <-ctx.Done():
		case <-time.After(time.Minute):
		}
	}
}

func watch(ctx context.Context, changed func([]app.Player)) error {
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	defer c.Close()
	news := make(chan *dbus.Signal, 100)
	c.Signal(news)
	if err := c.AddMatchSignal(dbus.WithMatchObjectPath(path), dbus.WithMatchInterface("org.freedesktop.DBus.Properties")); err != nil {
		return err
	}
	if err := c.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg0Namespace(root)); err != nil {
		return err
	}
	if err := c.AddMatchSignal(dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(player), dbus.WithMatchMember("Seeked")); err != nil {
		return err
	}
	seen := covers{}
	for {
		l, err := list(ctx, c, seen)
		if err != nil {
			return err
		}
		changed(l)
		select {
		case <-ctx.Done():
			return nil
		case _, ok := <-news:
			if !ok {
				return errors.New("the desktop has gone")
			}
		}
		// Several changes often come at once.
		time.Sleep(150 * time.Millisecond)
		for len(news) > 0 {
			<-news
		}
	}
}

func list(ctx context.Context, c *dbus.Conn, seen covers) ([]app.Player, error) {
	var names []string
	if err := c.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.ListNames", 0).Store(&names); err != nil {
		return nil, err
	}
	slices.Sort(names)
	var l []app.Player
	for _, n := range names {
		if !strings.HasPrefix(n, prefix) || n == proxies || elsewhere(n) {
			continue
		}
		if p, ok := describe(ctx, c, n, seen); ok {
			l = append(l, p)
		}
	}
	return l, nil
}

// elsewhere tells whether a player is that of another device, which KDE Connect or
// GSConnect show here. Passed on, it would seem to belong to this computer, and
// controlling it could end where it began.
func elsewhere(name string) bool {
	name = strings.ToLower(strings.TrimPrefix(name, prefix))
	return strings.HasPrefix(name, "kdeconnect") || strings.HasPrefix(name, "gsconnect")
}

func describe(ctx context.Context, c *dbus.Conn, name string, seen covers) (app.Player, bool) {
	// One that hangs must not keep the others.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	o := c.Object(name, path)
	var m map[string]dbus.Variant
	if o.CallWithContext(ctx, "org.freedesktop.DBus.Properties.GetAll", dbus.FlagNoAutoStart, player).Store(&m) != nil {
		return app.Player{}, false
	}
	p := app.Player{ID: strings.TrimPrefix(name, prefix), Volume: -1}
	var v dbus.Variant
	if o.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart, root, "Identity").Store(&v) == nil {
		p.Name = text(v)
	}
	if p.Name == "" {
		p.Name = p.ID
	}
	status := text(m["PlaybackStatus"])
	p.Playing = status == "Playing"
	p.CanNext, _ = m["CanGoNext"].Value().(bool)
	p.CanPrevious, _ = m["CanGoPrevious"].Value().(bool)
	if x, ok := m["Volume"].Value().(float64); ok && !math.IsNaN(x) {
		p.Volume = int(math.Round(100 * min(1, max(0, x))))
	}
	about, _ := m["Metadata"].Value().(map[string]dbus.Variant)
	p.Title, p.Album = text(about["xesam:title"]), text(about["xesam:album"])
	if n := number(about["mpris:length"]); n > 0 {
		p.Length, p.Position = seconds(n), seconds(number(m["Position"]))
		p.CanSeek, _ = m["CanSeek"].Value().(bool)
	}
	p.Art = seen.get(name, text(about["mpris:artUrl"]))
	artists, _ := about["xesam:artist"].Value().([]string)
	p.Artist = strings.Join(artists, ", ")
	return p, status != "Stopped" || p.Title != ""
}

const mostCover = 8 << 20

// covers has the last picture of each player, so that its file is not read again for
// each change of the volume.
type covers map[string]cover

type cover struct{ url, stamp, art string }

// get returns a picture in base64. One that is on the net is not fetched: the user
// may not want this computer to be seen asking for it.
func (l covers) get(player, address string) string {
	if kind, data, ok := strings.Cut(address, ";base64,"); ok && strings.HasPrefix(kind, "data:image/") && len(data) < 4*mostCover/3 {
		return data
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "file" || u.Host != "" && u.Host != "localhost" {
		return ""
	}
	i, err := os.Stat(u.Path)
	if err != nil || !i.Mode().IsRegular() || i.Size() > mostCover {
		return ""
	}
	stamp := fmt.Sprint(i.ModTime(), i.Size())
	if x := l[player]; x.url == address && x.stamp == stamp {
		return x.art
	}
	b, err := os.ReadFile(u.Path)
	if err != nil || len(b) > mostCover {
		return ""
	}
	x := cover{address, stamp, base64.StdEncoding.EncodeToString(b)}
	l[player] = x
	return x.art
}

// number reads one of microseconds. Some players do not use the type they should.
func number(v dbus.Variant) int64 {
	switch n := v.Value().(type) {
	case int64:
		return n
	case uint64:
		return int64(min(n, math.MaxInt64))
	case int32:
		return int64(n)
	case uint32:
		return int64(n)
	case float64:
		if n > 0 && n < 1e15 {
			return int64(n)
		}
	}
	return 0
}

func seconds(us int64) int { return int(us / 1e6) }

// seek jumps to a second of the song.
func seek(ctx context.Context, o dbus.BusObject, to int) error {
	var m map[string]dbus.Variant
	if err := o.CallWithContext(ctx, "org.freedesktop.DBus.Properties.GetAll", dbus.FlagNoAutoStart, player).Store(&m); err != nil {
		return err
	}
	about, _ := m["Metadata"].Value().(map[string]dbus.Variant)
	us := int64(to) * 1e6
	track, ok := about["mpris:trackid"].Value().(dbus.ObjectPath)
	if !ok {
		track = dbus.ObjectPath(text(about["mpris:trackid"]))
	}
	if track.IsValid() {
		return o.CallWithContext(ctx, player+".SetPosition", dbus.FlagNoAutoStart, track, us).Err
	}
	return o.CallWithContext(ctx, player+".Seek", dbus.FlagNoAutoStart, us-number(m["Position"])).Err
}

func text(v dbus.Variant) string {
	s, _ := v.Value().(string)
	return s
}

// Do tells a player to do something.
func Do(id, action string, value int) error {
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	o := c.Object(prefix+id, path)
	method := map[string]string{"play": "PlayPause", "next": "Next", "previous": "Previous", "pause": "Pause", "resume": "Play"}[action]
	switch {
	case action == "volume":
		err = o.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Set", dbus.FlagNoAutoStart, player, "Volume", dbus.MakeVariant(float64(value)/100)).Err
	case action == "seek":
		err = seek(ctx, o, value)
	case method != "":
		err = o.CallWithContext(ctx, player+"."+method, dbus.FlagNoAutoStart).Err
	default:
		err = errors.New("not understood")
	}
	var e dbus.Error
	if errors.As(err, &e) && (e.Name == "org.freedesktop.DBus.Error.ServiceUnknown" || e.Name == "org.freedesktop.DBus.Error.NameHasNoOwner") {
		return errors.New("that player is gone")
	}
	return err
}
