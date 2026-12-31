package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"personalsync/app"
	"personalsync/profile"
)

func parseOnOff(s string) (bool, error) {
	if s != "on" && s != "off" {
		return false, errors.New("say on or off")
	}
	return s == "on", nil
}

// myself is the command "me".
func myself(p *profile.Profile, args []string) error {
	do := func(r app.Request) error { return app.Ask(p, r, nil) }
	if len(args) == 0 {
		var s app.State
		if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
			return err
		}
		if s.Me.ID == "" {
			fmt.Println("You have no card yet. Make one with: personalsync me create NAME")
			return nil
		}
		fmt.Printf("%s\n%s\nothers also see: %s\ndevices, in the order in which others try them (* can add and remove devices):\n", s.Me.Name, s.Me.ID, strings.Join(append([]string{"name", "devices"}, s.Me.Fields...), " "))
		for _, d := range s.Me.Devices {
			mark := " "
			if d.HasKey {
				mark = "*"
			}
			fmt.Printf("  %s %s\n", mark, d.Name)
		}
		if !s.Me.Confirmed {
			fmt.Println("This device has not been confirmed as yours. Do that on one with a *.")
		}
		for _, r := range s.Me.Requests {
			what := "add"
			if r.Remove {
				what = "remove"
			}
			fmt.Printf("%s asks to %s %q: personalsync me confirm|refuse %q\n", r.By, what, r.Name, r.Name)
		}
		return nil
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "create", "rename":
		return do(app.Request{Do: "me." + cmd, Name: strings.Join(args, " ")})
	case "mail":
		if len(args) != 2 {
			return errors.New("usage: me mail tell|learn on|off")
		}
		on, err := parseOnOff(args[1])
		if err != nil {
			return err
		}
		return do(app.Request{Do: "me.mail", Kind: args[0], Yes: on})
	case "fields":
		r := app.Request{Do: "me.fields", List: []string{}}
		for _, f := range args {
			r.List = append(r.List, strings.ToUpper(f))
		}
		return do(r)
	case "order":
		r := app.Request{Do: "me.order"}
		for _, n := range args {
			id, err := deviceNamed(p, n)
			if err != nil {
				return err
			}
			r.List = append(r.List, id.Onion())
		}
		return do(r)
	case "confirm", "refuse":
		var s app.State
		if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
			return err
		}
		name := strings.Join(args, " ")
		i := slices.IndexFunc(s.Me.Requests, func(r app.KeyRequest) bool { return r.Name == name })
		if i < 0 {
			return fmt.Errorf("there is no question about %q", name)
		}
		return do(app.Request{Do: "me.answer", ID: s.Me.Requests[i].ID, Yes: cmd == "confirm"})
	case "key":
		if len(args) != 2 {
			return errors.New("usage: me key DEVICE on|off")
		}
		id, err := deviceNamed(p, args[0])
		if err != nil {
			return err
		}
		yes, err := parseOnOff(args[1])
		if err != nil {
			return err
		}
		return do(app.Request{Do: "me.key", ID: id.Onion(), Yes: yes})
	case "backup":
		var out map[string]string
		if err := app.Ask(p, app.Request{Do: "me.backup"}, &out); err != nil {
			return err
		}
		fmt.Println(out["code"])
		return nil
	case "restore":
		return do(app.Request{Do: "me.restore", Code: strings.Join(args, "")})
	case "leave":
		return do(app.Request{Do: "me.leave"})
	case "card":
		var out map[string]string
		if err := app.Ask(p, app.Request{Do: "me.card"}, &out); err != nil {
			return err
		}
		fmt.Print(out["text"])
		return nil
	}
	return fmt.Errorf("unknown: me %s", cmd)
}

func friendNamed(p *profile.Profile, name string) (app.Friend, error) {
	var s app.State
	if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
		return app.Friend{}, err
	}
	var found []app.Friend
	for _, f := range s.People {
		if f.Name == name || f.ID == name {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		return app.Friend{}, fmt.Errorf("%d people are named %q; see: personalsync friend", len(found), name)
	}
	return found[0], nil
}

// friend is about other people.
func friend(p *profile.Profile, args []string) error {
	if len(args) == 0 {
		var s app.State
		if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
			return err
		}
		for _, f := range s.People {
			how := "in the address book only"
			switch {
			case f.Linked:
				how = "connected"
			case f.Trusted && f.Met:
				how = "not online"
			case f.Trusted:
				how = "waiting until they add you too"
			}
			fmt.Printf("%s\t%s\t%s\n", f.Name, how, f.ID)
		}
		for _, x := range s.Asked {
			fmt.Printf("%s\twants to connect: %q\t%s\n", x.Name, x.Text, x.ID)
		}
		return nil
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "code":
		return pairAs(p, args, "friend")
	case "ask":
		if len(args) < 2 {
			return errors.New("usage: friend ask GROUP POST [TEXT]")
		}
		g, err := groupNamed(p, args[0])
		if err != nil {
			return err
		}
		return app.Ask(p, app.Request{Do: "person.ask", ID: g.ID, Key: args[1], Text: strings.Join(args[2:], " ")}, nil)
	case "accept", "refuse":
		var s app.State
		if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
			return err
		}
		name := strings.Join(args, " ")
		l := slices.DeleteFunc(s.Asked, func(x app.Asked) bool { return x.Name != name && x.ID != name })
		if len(l) != 1 {
			return fmt.Errorf("%d people named %q have asked; use the long name that \"friend\" shows", len(l), name)
		}
		return app.Ask(p, app.Request{Do: "person.answer", ID: l[0].ID, Yes: cmd == "accept"}, nil)
	case "add":
		if len(args) != 1 {
			return errors.New("usage: friend add FILE")
		}
		b, err := os.ReadFile(args[0])
		if err != nil {
			return err
		}
		return app.Ask(p, app.Request{Do: "person.add", Text: string(b)}, nil)
	case "mail":
		if len(args) != 2 {
			return errors.New("usage: friend mail NAME direct|only|never")
		}
		f, err := friendNamed(p, args[0])
		if err != nil {
			return err
		}
		return app.Ask(p, app.Request{Do: "person.mail", ID: f.ID, Kind: args[1]}, nil)
	case "address":
		if len(args) != 3 {
			return errors.New("usage: friend address NAME ADDRESS on|off")
		}
		on, err := parseOnOff(args[2])
		if err != nil {
			return err
		}
		f, err := friendNamed(p, args[0])
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(f.Emails, func(e app.Email) bool { return strings.EqualFold(e.Address, args[1]) }) {
			return fmt.Errorf("the contact of %s does not have the address %s", f.Name, args[1])
		}
		return app.Ask(p, app.Request{Do: "person.email", ID: f.ID, Key: args[1], Yes: on}, nil)
	case "known", "meet", "forget":
		var s app.State
		if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
			return err
		}
		name := strings.Join(args, " ")
		var found []app.Writer
		for _, w := range s.Writers {
			if cmd == "known" {
				note := ""
				if w.Wrong {
					note = "WARNING: not the person that you know with this address"
				} else if w.Several {
					note = "WARNING: different people have signed with this address"
				}
				fmt.Printf("%s\t%s\t%s\t%s\n", w.Name, w.Address, w.ID, note)
			} else if w.Name == name || w.Address == name || w.ID == name {
				found = append(found, w)
			}
		}
		if cmd == "known" {
			return nil
		}
		if len(found) != 1 {
			return fmt.Errorf("%d people known from mail are named %q; see: personalsync friend known", len(found), name)
		}
		return app.Ask(p, app.Request{Do: "person.meet", ID: found[0].ID, Key: found[0].Address, Yes: cmd == "meet"}, nil)
	case "shares", "share", "show", "hide":
		return shares(p, cmd, args)
	case "connect", "disconnect":
		f, err := friendNamed(p, strings.Join(args, " "))
		if err != nil {
			return err
		}
		return app.Ask(p, app.Request{Do: "person.trust", ID: f.ID, Yes: cmd == "connect"}, nil)
	}
	return fmt.Errorf("unknown: friend %s", cmd)
}

// talk shows a conversation, or writes in it.
func talk(p *profile.Profile, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: talk NAME [TEXT...]")
	}
	f, err := friendNamed(p, args[0])
	if err != nil {
		return err
	}
	if text := strings.Join(args[1:], " "); text != "" {
		return app.Ask(p, app.Request{Do: "talk.say", ID: f.ID, Text: text}, nil)
	}
	var list []app.TalkMessage
	if err := app.Ask(p, app.Request{Do: "talk", ID: f.ID}, &list); err != nil {
		return err
	}
	for _, m := range list {
		who, note := f.Name, ""
		if m.Mine {
			who = "You"
			if !m.Arrived {
				note = " (waiting)"
			}
		}
		fmt.Printf("%s  %s%s: %s\n", m.Time.Local().Format("2006-01-02 15:04"), who, note, strings.ReplaceAll(m.Text, "\n", "\n    "))
	}
	return app.Ask(p, app.Request{Do: "talk.read", ID: f.ID}, nil)
}
