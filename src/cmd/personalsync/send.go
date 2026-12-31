package main

import (
	"errors"
	"path/filepath"
	"strings"

	"personalsync/app"
	"personalsync/profile"
)

func sendFiles(p *profile.Profile, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: send DEVICE FILE...")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	r := app.Request{Do: "file.send", ID: id.Onion()}
	for _, f := range args[1:] {
		if f, err = filepath.Abs(f); err != nil {
			return err
		}
		r.Files = append(r.Files, f)
	}
	return app.Ask(p, r, nil)
}

func shareClipboard(p *profile.Profile, args []string) error {
	if len(args) != 2 || args[1] != "on" && args[1] != "off" {
		return errors.New("usage: clipboard DEVICE on|off")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	return app.Ask(p, app.Request{Do: "clipboard.share", ID: id.Onion(), Yes: args[1] == "on"}, nil)
}

func allowControl(p *profile.Profile, args []string) error {
	if len(args) != 2 || args[1] != "on" && args[1] != "off" {
		return errors.New("usage: control DEVICE on|off")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	return app.Ask(p, app.Request{Do: "control.allow", ID: id.Onion(), Yes: args[1] == "on"}, nil)
}

func beside(p *profile.Profile, args []string) error {
	if len(args) != 2 {
		return errors.New("usage: beside DEVICE left|right|above|below|off")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	side := args[1]
	if side == "off" {
		side = ""
	}
	return app.Ask(p, app.Request{Do: "share", ID: id.Onion(), Side: side}, nil)
}

func call(p *profile.Profile, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: call DEVICE NUMBER|answer|reject|mute|end")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	r := app.Request{Do: "call.do", ID: id.Onion(), Action: args[1]}
	if !app.IsCallAction(r.Action) {
		r.Action, r.Number = "dial", strings.Join(args[1:], "")
	}
	return app.Ask(p, r, nil)
}
