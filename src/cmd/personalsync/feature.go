package main

import (
	"errors"
	"fmt"

	"personalsync/app"
	"personalsync/profile"
)

var featureText = map[string]string{
	"imap":   "mail programs on this device can read mail",
	"smtp":   "mail programs on this device can send",
	"dav":    "calendar and contact programs can connect",
	"ldap":   "programs can look up contacts",
	"nntp":   "newsreaders can read and write in groups",
	"matrix": "Matrix programs can read and write in conversations and groups",
	"xmpp":   "XMPP programs can do the same",
	"tls":    "these also accept encrypted connections",
	"fetch":  "this device fetches mail from your accounts",
	"lan":    "direct links on the local network",
	"tor":    "links through Tor",
}

func feature(p *profile.Profile, args []string) error {
	if len(args) == 0 {
		var s app.State
		on, err := app.SavedFeatures(p)
		if e := app.Ask(p, app.Request{Do: "state"}, &s); e == nil {
			on, err = s.Features, nil
		}
		if err != nil {
			return err
		}
		for _, name := range app.Features {
			if name == "phone" {
				continue // only for the Android application
			}
			fmt.Printf("%-6s %-4s %s\n", name, map[bool]string{true: "on", false: "off"}[on[name]], featureText[name])
		}
		return nil
	}
	on := args[len(args)-1] == "on"
	if len(args) < 2 || !on && args[len(args)-1] != "off" {
		return errors.New(`expected names and then "on" or "off", such as: feature imap smtp off`)
	}
	for _, name := range args[:len(args)-1] {
		err := app.Ask(p, app.Request{Do: "feature", Name: name, Yes: on}, nil)
		if errors.Is(err, app.ErrNotRunning) {
			err = app.SaveFeature(p, name, on)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
