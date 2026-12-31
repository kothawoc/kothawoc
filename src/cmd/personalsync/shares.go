package main

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"personalsync/app"
	"personalsync/dav"
	"personalsync/profile"
)

// shares is about calendars and address books that people share.
func shares(p *profile.Profile, cmd string, args []string) error {
	if want := map[string]int{"shares": 1, "share": 3, "show": 2, "hide": 2}[cmd]; len(args) != want {
		return errors.New("usage: friend shares NAME | share NAME CALENDAR|BOOK busy|read|full|off | show|hide NAME CALENDAR|BOOK")
	}
	f, err := friendNamed(p, args[0])
	if err != nil {
		return err
	}
	var mine []dav.Collection
	for _, kind := range []string{dav.Calendars, dav.Contacts} {
		var l []dav.Collection
		if err := app.Ask(p, app.Request{Do: "collections", Kind: kind}, &l); err != nil {
			return err
		}
		mine = append(mine, l...)
	}
	pick := func(name string, ids, names []string) (string, error) {
		var found []string
		for i, id := range ids {
			if id == name || strings.EqualFold(names[i], name) {
				found = append(found, id)
			}
		}
		if len(found) != 1 {
			return "", fmt.Errorf("%d are named %q; choose one of: %s", len(found), name, strings.Join(ids, ", "))
		}
		return found[0], nil
	}
	var ids, names []string
	switch cmd {
	case "shares":
		for _, c := range append(mine, dav.Collection{ID: dav.Calendars, Name: "All calendars"}) {
			if l := f.Gives[c.ID]; l != "" {
				fmt.Printf("you share\t%s\t%s\t%s\n", c.Name, path.Dir(c.ID), l)
			}
		}
		for _, g := range f.Gets {
			hidden := ""
			if !g.Shown {
				hidden = "hidden"
			}
			fmt.Printf("they share\t%s\t%s\t%s\t%s\n", g.Name, g.Kind, g.Level, hidden)
		}
		return nil
	case "share":
		ids, names = append(ids, dav.Calendars), append(names, "all calendars")
		for _, c := range mine {
			if c.Level == "" || c.Level == dav.Ended {
				ids, names = append(ids, c.ID), append(names, c.Name)
			}
		}
		id, err := pick(args[1], ids, names)
		if err != nil {
			return err
		}
		level := args[2]
		if level == "off" {
			level = ""
		} else if level == "" {
			return errors.New("say busy, read, full or off")
		}
		return app.Ask(p, app.Request{Do: "person.share", ID: f.ID, Folder: id, Kind: level}, nil)
	}
	for _, g := range f.Gets {
		ids, names = append(ids, g.ID), append(names, g.Name)
	}
	id, err := pick(args[1], ids, names)
	if err != nil {
		return err
	}
	return app.Ask(p, app.Request{Do: "person.show", ID: f.ID, Key: id, Yes: cmd == "show"}, nil)
}
