package main

import (
	stdctx "context"

	"personalsync/remote"
)

// openHands lets another device use this phone. Hands.java does it.
func openHands(stdctx.Context, remote.Tokens, func() []remote.Screen) (remote.Device, error) {
	size := func() (w, h float64, err error) {
		a, err := androidData{}.call(phoneRequest{Do: "hands", Action: "size"})
		return a.W, a.H, err
	}
	if _, _, err := size(); err != nil { // not allowed in Android's settings
		return nil, err
	}
	return remote.NewTouch(func(t remote.Touch) error {
		r := phoneRequest{Do: "hands", Action: t.Do, X: t.X, Y: t.Y, Key: t.Key, Text: t.Text, Value: t.Mods}
		switch {
		case t.Do == "press" || t.Do == "release":
			r.Value = int(t.Button)
		case t.Code:
			r.Action = "code"
		}
		_, err := androidData{}.call(r)
		return err
	}, size), nil
}
