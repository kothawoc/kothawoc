//go:build !android

package main

import (
	"encoding/json"
	"errors"

	"personalsync/app"
	"personalsync/clipboard"
	"personalsync/remote"
)

// desk connects the clipboard: the desktop's manager, or else the window
// system's by way of Qt, which tells about changes with "clipboard.changed".
func desk(o *app.Options) {
	if remote.Possible() {
		o.Remote, o.Capture = remote.Open, remote.OpenCapture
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
}
