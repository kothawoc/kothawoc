package main

import (
	"fmt"
	"strings"

	"personalsync/app"
	"personalsync/dav"
	"personalsync/profile"
)

// collections is for calendars and for address books.
func collections(p *profile.Profile, kind string, args []string) error {
	var list []dav.Collection
	if err := app.Ask(p, app.Request{Do: "collections", Kind: kind}, &list); err != nil {
		return err
	}
	if len(args) == 0 {
		for _, c := range list {
			fmt.Printf("%-30s %6d  %s\n", c.Name, c.Items, c.Color)
		}
		return nil
	}
	usage := fmt.Errorf("usage: %s [add NAME [#COLOUR] | rename NAME NEW [#COLOUR] | remove NAME]", kind)
	color := ""
	do, args := args[0], args[1:]
	if n := len(args); n > 1 && strings.HasPrefix(args[n-1], "#") {
		color, args = args[n-1], args[:n-1]
	}
	if do == "add" && len(args) == 1 {
		return app.Ask(p, app.Request{Do: "collection.add", Kind: kind, Name: args[0], Color: color}, nil)
	}
	if !(do == "rename" && len(args) == 2 || do == "remove" && len(args) == 1 && color == "") {
		return usage
	}
	var found []string
	for _, c := range list {
		if strings.EqualFold(c.Name, args[0]) || c.ID == args[0] {
			found = append(found, c.ID)
		}
	}
	if len(found) == 0 {
		return fmt.Errorf("there is none named %q", args[0])
	}
	if len(found) > 1 {
		return fmt.Errorf("several have that name; use one of %s instead", strings.Join(found, ", "))
	}
	if do == "remove" {
		return app.Ask(p, app.Request{Do: "collection.remove", ID: found[0]}, nil)
	}
	return app.Ask(p, app.Request{Do: "collection.change", ID: found[0], Name: args[1], Color: color}, nil)
}
