package main

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"

	"kothawoc/app"
	"kothawoc/profile"
)

var featureText = map[string]string{
	"imap":      "mail programs on this device can read mail",
	"smtp":      "mail programs on this device can send",
	"dav":       "calendar and contact programs can connect",
	"ldap":      "programs can look up contacts",
	"nntp":      "newsreaders can read and write in groups",
	"matrix":    "Matrix programs can read and write in conversations and groups",
	"xmpp":      "XMPP programs can do the same",
	"syncthing": "Syncthing can reach your other devices through this one",
	"tls":       "these also accept encrypted connections",
	"fetch":     "this device fetches mail from your accounts",
	"lan":       "direct links on the local network",
	"tor":       "links through Tor",
}

// port shows or sets where programs on this device find the services.
func port(p *profile.Profile, args []string) error {
	if len(args) == 0 {
		var s app.State
		ports, err := app.SavedPorts(p)
		if e := app.Ask(p, app.Request{Do: "state"}, &s); e == nil {
			ports, err = s.Ports, nil
		}
		if err != nil {
			return err
		}
		for _, name := range app.Features {
			if q, ok := ports[name]; ok {
				fmt.Printf("%-9s %5d", name, q.Port)
				if q.TLS != 0 {
					fmt.Printf(", with TLS %5d", q.TLS)
				}
				for _, x := range s.Services {
					if x.Name == name && x.Problem+x.TLSProblem != "" {
						fmt.Print("  ", cmp.Or(x.Problem, x.TLSProblem))
					}
				}
				fmt.Println()
			}
		}
		return nil
	}
	var q app.Port
	var err error
	if len(args) < 2 || len(args) > 3 || args[1] == "default" && len(args) > 2 {
		return errors.New("expected a name and one or two ports, such as: port imap 6143 16143")
	}
	if args[1] != "default" {
		if q.Port, err = strconv.Atoi(args[1]); err == nil && len(args) > 2 {
			q.TLS, err = strconv.Atoi(args[2])
		}
		if err != nil {
			return err
		}
	}
	err = app.Ask(p, app.Request{Do: "port", Name: args[0], Port: q}, nil)
	if errors.Is(err, app.ErrNotRunning) {
		err = app.SavePort(p, args[0], q)
	}
	return err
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
			fmt.Printf("%-9s %-4s %s\n", name, map[bool]string{true: "on", false: "off"}[on[name]], featureText[name])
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
