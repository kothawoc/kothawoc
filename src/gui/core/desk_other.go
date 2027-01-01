//go:build !android

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"personalsync/app"
	"personalsync/clipboard"
	"personalsync/media"
	"personalsync/notes"
	"personalsync/remote"
	_ "personalsync/remote/xkb"
	"personalsync/screen"
	"personalsync/screen/vp8"
	"personalsync/sound"
)

// desk connects the clipboard: the desktop's manager, or else the window
// system's by way of Qt, which tells about changes with "clipboard.changed".
func desk(o *app.Options) {
	o.Battery, o.Run = app.LinuxBattery, app.RunCommand
	if sound.Possible() {
		sound.Tidy()
		o.Record, o.RecordQuiet, o.Play = sound.Record, sound.RecordQuiet, sound.Play
		o.SetSpeaker, o.WatchSpeakers = sound.SetSpeaker, sound.WatchSpeakers
	}
	if screen.Possible() {
		o.Screen = screen.Open
		o.DesktopAsks = os.Getenv("WAYLAND_DISPLAY") != ""
	}
	o.Compress = func() screen.Encoder { return vp8.NewEncoder(1920, 1000) }
	o.Expand = func() (screen.Decoder, error) { return vp8.NewDecoder() }
	o.ShowScreen = showScreen
	if _, err := os.Stat(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "pipewire-0")); err == nil && screen.HasCamera {
		o.ShowCamera = func(name string) (app.CameraOut, error) {
			c, err := screen.NewCamera(name)
			if err != nil {
				return nil, err
			}
			return c, nil
		}
	}
	if media.Possible() {
		o.WatchMedia, o.Media = media.Watch, media.Do
	}
	if remote.Possible() {
		o.Remote, o.Capture = remote.Open, remote.OpenCapture
	}
	// The tray's messages have no buttons, so notes that need some go to the desktop
	// directly.
	if show := notes.Show(); show != nil {
		plain := o.Notify
		o.Notify = func(n app.Note) error {
			if n.Act == nil && n.Reply == nil && !n.Gone && !strings.HasPrefix(n.ID, "call ") {
				return plain(n)
			}
			err := show(n)
			if err != nil && !n.Gone {
				return plain(n)
			}
			return err
		}
	}
	o.WatchClipboard, o.GetClipboard = clipboard.Watch, clipboard.Get
	o.SetClipboard = func(text string) error {
		err := clipboard.Set(text)
		if errors.Is(err, clipboard.ErrNone) {
			b, _ := json.Marshal(map[string]string{"event": "clipboard", "text": text})
			deliver(b)
			return nil
		}
		return err
	}
	o.GetPicture = clipboard.GetPicture
	o.SetPicture = func(p []byte) error {
		err := clipboard.SetPicture(p)
		if errors.Is(err, clipboard.ErrNone) {
			b, _ := json.Marshal(map[string]any{"event": "clipboard", "picture": p})
			deliver(b)
			return nil
		}
		return err
	}
}
