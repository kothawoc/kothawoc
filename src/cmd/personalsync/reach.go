package main

import (
	"errors"
	"flag"
	"fmt"

	"personalsync/app"
	"personalsync/profile"
)

func notify(p *profile.Profile, args []string) error {
	fs := flag.NewFlagSet("notify", flag.ExitOnError)
	to := fs.String("to", "", "device")
	fs.Parse(args)
	if fs.NArg() < 1 || fs.NArg() > 2 {
		return errors.New("usage: notify [-to DEVICE] TITLE [TEXT]")
	}
	r := app.Request{Do: "notify", Title: fs.Arg(0), Text: fs.Arg(1)}
	if *to != "" {
		id, err := deviceNamed(p, *to)
		if err != nil {
			return err
		}
		r.ID = id.Onion()
	}
	var sent []app.Sent
	if err := app.Ask(p, r, &sent); err != nil {
		return err
	}
	shown := 0
	for _, s := range sent {
		if s.Problem == "" {
			shown++
			s.Problem = "shown"
			if s.Later {
				s.Problem = "not connected; it is shown there if it connects within 3 days"
			}
		}
		fmt.Printf("%s: %s\n", s.Device, s.Problem)
	}
	if shown == 0 {
		return errors.New("no device showed it")
	}
	return nil
}

func tunnels(p *profile.Profile, args []string) error {
	usage := errors.New("usage: tunnel [allow ADDRESS DEVICE|all | deny ADDRESS [DEVICE] | add PORT DEVICE ADDRESS | remove PORT]")
	if len(args) == 0 {
		return listTunnels(p)
	}
	device := func(name string) (string, error) {
		if name == "all" || name == "" {
			return name, nil
		}
		id, err := deviceNamed(p, name)
		return id.Onion(), err
	}
	r := app.Request{Do: "tunnel." + args[0]}
	name := ""
	switch n := len(args) - 1; {
	case args[0] == "allow" && n == 2, args[0] == "deny" && n == 2:
		r.Target, name = args[1], args[2]
	case args[0] == "deny" && n == 1:
		r.Target = args[1]
	case args[0] == "add" && n == 3:
		r.Listen, name, r.Target = args[1], args[2], args[3]
	case args[0] == "remove" && n == 1:
		r.Listen = args[1]
	default:
		return usage
	}
	var err error
	if r.ID, err = device(name); err != nil {
		return err
	}
	return app.Ask(p, r, nil)
}

func listTunnels(p *profile.Profile) error {
	var s app.State
	if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
		return err
	}
	name := func(id string) string {
		for _, d := range s.Devices {
			if d.ID == id {
				return d.Name
			}
		}
		return id
	}
	for _, t := range s.Tunnels {
		fmt.Printf("%s here is %s on %s\n", t.Listen, t.Target, name(t.Device))
		if t.Problem != "" {
			fmt.Printf("    last try: %s\n", t.Problem)
		}
	}
	for _, a := range s.Allowed {
		for _, d := range a.Devices {
			fmt.Printf("%s may be reached by %s\n", a.Target, name(d))
		}
	}
	if len(s.Tunnels)+len(s.Allowed) == 0 {
		fmt.Println("no tunnels, and other devices may not reach anything")
	}
	return nil
}
