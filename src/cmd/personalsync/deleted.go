package main

import (
	"errors"
	"fmt"

	"personalsync/app"
	"personalsync/profile"
	"personalsync/store"
)

func deleted(p *profile.Profile) error {
	var list []store.Deleted
	if err := app.Ask(p, app.Request{Do: "deleted"}, &list); err != nil {
		return err
	}
	for _, d := range list {
		fmt.Printf("%s %8s  %s\n", d.Time.Local().Format("2006-01-02 15:04"), size(d.Size), d.Path)
	}
	return nil
}

func restore(p *profile.Profile, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: restore PATH..., with paths that \"deleted\" shows")
	}
	for _, name := range args {
		if err := app.Ask(p, app.Request{Do: "restore", Name: name}, nil); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}
