package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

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

// versions lists the earlier versions of all files or one, or brings one back.
func versions(p *profile.Profile, args []string) error {
	var list []app.OldVersion
	if len(args) > 2 {
		return errors.New("usage: versions [PATH [NUMBER]]")
	}
	if err := app.Ask(p, app.Request{Do: "versions"}, &list); err != nil {
		return err
	}
	if len(args) == 0 {
		for _, v := range list {
			fmt.Printf("%s %8s  %s\n", v.Time.Local().Format("2006-01-02 15:04"), size(v.Size), v.Path)
		}
		return nil
	}
	list = slices.DeleteFunc(list, func(v app.OldVersion) bool { return v.Path != args[0] })
	if len(args) == 1 {
		for i, v := range list {
			fmt.Printf("%2d  until %s %8s  on %s\n", i+1, v.Time.Local().Format("2006-01-02 15:04"), size(v.Size), v.Name)
		}
		return nil
	}
	n, err := strconv.Atoi(args[1])
	if err != nil || n < 1 || n > len(list) {
		return fmt.Errorf("there is no such version; \"versions %s\" shows them", args[0])
	}
	return app.Ask(p, app.Request{Do: "version.restore", Version: list[n-1]}, nil)
}
