package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"personalsync/app"
	"personalsync/profile"
	"personalsync/store"
)

func skip(p *profile.Profile, args []string) error {
	var s app.State
	if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
		return err
	}
	folders, larger := s.Skip.Folders, s.Skip.Larger
	switch {
	case len(args) == 0:
		var have map[string]store.Usage
		if err := app.Ask(p, app.Request{Do: "folders"}, &have); err != nil {
			return err
		}
		for _, name := range slices.Sorted(maps.Keys(have)) {
			fmt.Printf("%-30s %8s  %d files\n", name+"/", size(have[name].Bytes), have[name].Files)
		}
		for _, f := range folders {
			fmt.Printf("%-30s left out\n", f+"/")
		}
		for _, f := range s.Skip.Files {
			fmt.Printf("%-30s left out\n", f)
		}
		for _, f := range s.Skip.Except {
			fmt.Printf("%-30s kept all the same\n", f)
		}
		if larger > 0 {
			fmt.Printf("Files over %s are not fetched.\n", size(larger))
		}
		if s.Skip.Waiting > 0 {
			fmt.Printf("%d files stay until another device has them.\n", s.Skip.Waiting)
		}
		return nil
	case args[0] == "list" && len(args) <= 2:
		var list []app.ElsewhereItem
		if err := app.Ask(p, app.Request{Do: "elsewhere", Folder: strings.Join(args[1:], "")}, &list); err != nil {
			return err
		}
		for _, it := range list {
			away := ""
			if it.Away != "" {
				away = "  (on " + it.Away + ", which is away)"
			}
			if it.Folder {
				fmt.Printf("%-50s %8s  %d files%s\n", it.Name+"/", size(it.Bytes), it.Files, away)
			} else {
				fmt.Printf("%-50s %8s%s\n", it.Name, size(it.Bytes), away)
			}
		}
		return nil
	case (args[0] == "fetch" || args[0] == "unfetch") && len(args) == 2:
		return app.Ask(p, app.Request{Do: "skip.want", Name: args[1], Yes: args[0] == "fetch"}, nil)
	case args[0] == "add" && len(args) > 1:
		folders = append(folders, args[1:]...)
	case args[0] == "remove" && len(args) > 1:
		for _, f := range args[1:] {
			f = strings.Trim(f, "/")
			if !slices.Contains(folders, f) {
				return fmt.Errorf("%q is not left out", f)
			}
			folders = slices.DeleteFunc(folders, func(g string) bool { return g == f })
		}
	case args[0] == "larger" && len(args) == 2:
		if larger = 0; args[1] != "off" {
			mb, err := strconv.ParseFloat(strings.TrimSuffix(strings.ToUpper(args[1]), "MB"), 64)
			if err != nil || !(mb > 0 && mb < 1e9) {
				return errors.New(`expected a size in MB, or "off"`)
			}
			larger = int64(mb * 1e6)
		}
	default:
		return errors.New("expected add FOLDER, remove FOLDER, larger MB|off, list [FOLDER], fetch PATH or unfetch PATH")
	}
	return app.Ask(p, app.Request{Do: "skip", Folders: folders, Larger: larger}, nil)
}

func size(b int64) string {
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(b)/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(b)/1e6)
	}
	return fmt.Sprintf("%d kB", (b+999)/1000)
}
