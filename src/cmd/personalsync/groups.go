package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"personalsync/app"
	"personalsync/profile"
)

// groupNamed finds a group by its title or ID, also at others.
func groupNamed(p *profile.Profile, name string) (app.GroupInfo, error) {
	var s app.State
	if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
		return app.GroupInfo{}, err
	}
	pick := func(l []app.GroupInfo) (found []app.GroupInfo) {
		for _, g := range l {
			if g.ID == name || strings.EqualFold(g.Title, name) {
				found = append(found, g)
			}
		}
		return found
	}
	found := pick(s.Groups)
	if len(found) == 0 {
		var l []app.GroupInfo
		if err := app.Ask(p, app.Request{Do: "group.browse"}, &l); err != nil {
			return app.GroupInfo{}, err
		}
		found = pick(l)
	}
	if len(found) != 1 {
		return app.GroupInfo{}, fmt.Errorf("%d groups are named %q; use the long name that \"group\" shows", len(found), name)
	}
	return found[0], nil
}

func showGroups(l []app.GroupInfo) {
	for _, g := range l {
		var is []string
		for what, yes := range map[string]bool{"subscribed": g.Subscribed, "on this device": g.Here, "removed": g.Removed} {
			if yes {
				is = append(is, what)
			}
		}
		if g.Unread > 0 {
			is = append(is, fmt.Sprint(g.Unread, " unread"))
		}
		if len(g.At) > 0 {
			is = append(is, "at "+strings.Join(g.At, ", "))
		}
		fmt.Printf("%s\t%s, by %s\t%s\t%s\n", g.Title, g.Kind, g.OwnerName, strings.Join(is, ", "), g.ID)
	}
}

func membersNamed(p *profile.Profile, names []string) ([]string, error) {
	out := []string{}
	for _, n := range names {
		f, err := friendNamed(p, n)
		if err != nil {
			return nil, err
		}
		out = append(out, f.ID)
	}
	return out, nil
}

func textArg(args []string) (string, error) {
	text := strings.Join(args, " ")
	if text != "-" {
		return text, nil
	}
	b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	return string(b), err
}

func showThreads(p *profile.Profile, l []app.Thread) {
	for _, t := range l {
		all := []app.PostInfo{t.PostInfo}
		var x []app.PostInfo
		if app.Ask(p, app.Request{Do: "group.thread", ID: t.Group, Key: t.Key}, &x) == nil { // not if it is on another device
			all = x
		}
		for _, q := range all {
			in, unread := strings.Repeat("  ", q.Depth), ""
			if !q.Read {
				unread = "* "
			}
			fmt.Printf("%s%s%s  %s, %s, %s\n", in, unread, q.Key, q.AuthorName, q.Time.Local().Format("2006-01-02 15:04"), q.GroupTitle)
			if q.Depth == 0 {
				fmt.Printf("%s  %s\n", in, q.Subject)
			}
			fmt.Printf("%s  %s\n", in, strings.ReplaceAll(q.Text, "\n", "\n  "+in))
		}
		fmt.Println()
	}
}

// groups is the command "group".
func groups(p *profile.Profile, args []string) error {
	do := func(r app.Request) error { return app.Ask(p, r, nil) }
	if len(args) == 0 {
		var s app.State
		if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
			return err
		}
		showGroups(s.Groups)
		return nil
	}
	cmd, args := args[0], args[1:]
	switch {
	case cmd == "browse":
		var l []app.GroupInfo
		if err := app.Ask(p, app.Request{Do: "group.browse"}, &l); err != nil {
			return err
		}
		showGroups(l)
		return nil
	case cmd == "show" && len(args) == 0:
		var l []app.Thread
		if err := app.Ask(p, app.Request{Do: "feed"}, &l); err != nil {
			return err
		}
		showThreads(p, l)
		return nil
	case cmd == "create" && len(args) >= 2:
		members, err := membersNamed(p, args[2:])
		if err != nil {
			return err
		}
		var out map[string]string
		if err := app.Ask(p, app.Request{Do: "group.create", Kind: args[0], Name: args[1], List: members}, &out); err != nil {
			return err
		}
		fmt.Println(out["id"])
		return nil
	case len(args) == 0:
		return errors.New("which group?")
	}
	g, err := groupNamed(p, args[0])
	if err != nil {
		return err
	}
	args = args[1:]
	switch cmd {
	case "show":
		var l []app.Thread
		if err := app.Ask(p, app.Request{Do: "group.posts", ID: g.ID}, &l); err != nil {
			return err
		}
		showThreads(p, l)
		return nil
	case "members":
		if g.Kind != "private" {
			return errors.New("only private groups have members")
		}
		l, err := membersNamed(p, args)
		if err != nil {
			return err
		}
		return do(app.Request{Do: "group.change", ID: g.ID, Name: g.Title, Text: g.Description, List: l})
	case "subscribe":
		return do(app.Request{Do: "group.subscribe", ID: g.ID, Yes: true})
	case "leave":
		if err := do(app.Request{Do: "group.subscribe", ID: g.ID}); err != nil {
			return err
		}
		return do(app.Request{Do: "group.carry", ID: g.ID})
	case "remove", "read":
		return do(app.Request{Do: "group." + cmd, ID: g.ID})
	case "carry":
		if len(args) < 2 {
			return errors.New("usage: group carry GROUP DEVICE on|off [DAYS]")
		}
		id, err := deviceNamed(p, args[0])
		if err != nil {
			return err
		}
		yes, err := parseOnOff(args[1])
		if err != nil {
			return err
		}
		days := 0
		if len(args) > 2 {
			if days, err = strconv.Atoi(args[2]); err != nil {
				return err
			}
		}
		return do(app.Request{Do: "group.carry", ID: g.ID, Key: id.Onion(), Yes: yes, Days: days})
	case "space":
		if len(args) == 0 {
			var s app.State
			if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
				return err
			}
			fmt.Printf("The posts here take %d MB of at most %d MB.\n", s.GroupSpace.Used, s.GroupSpace.Most)
			return nil
		}
		mb, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil || len(args) != 1 {
			return errors.New("usage: group space [MB]")
		}
		return app.Ask(p, app.Request{Do: "group.space", Larger: mb}, nil)
	case "post":
		text, err := textArg(args)
		if err != nil {
			return err
		}
		return do(app.Request{Do: "group.post", ID: g.ID, Text: text})
	case "answer":
		if len(args) < 2 {
			return errors.New("usage: group answer GROUP POST TEXT")
		}
		text, err := textArg(args[1:])
		if err != nil {
			return err
		}
		return do(app.Request{Do: "group.post", ID: g.ID, Key: args[0], Text: text})
	case "delete":
		if len(args) != 1 {
			return errors.New("usage: group delete GROUP POST")
		}
		return do(app.Request{Do: "group.delete", ID: g.ID, Key: args[0]})
	}
	return fmt.Errorf("unknown: group %s", cmd)
}
