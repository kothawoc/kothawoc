package main

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"personalsync/app"
	"personalsync/profile"
	"personalsync/sound"
)

func sendFiles(p *profile.Profile, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: send DEVICE FILE...")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	r := app.Request{Do: "file.send", ID: id.Onion()}
	for _, f := range args[1:] {
		if f, err = filepath.Abs(f); err != nil {
			return err
		}
		r.Files = append(r.Files, f)
	}
	return app.Ask(p, r, nil)
}

func shareClipboard(p *profile.Profile, args []string) error {
	if len(args) != 2 || args[1] != "on" && args[1] != "off" && args[1] != "send" {
		return errors.New("usage: clipboard DEVICE send|on|off")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	if args[1] == "send" {
		return app.Ask(p, app.Request{Do: "clipboard.send", ID: id.Onion(), Action: "current"}, nil)
	}
	return app.Ask(p, app.Request{Do: "clipboard.share", ID: id.Onion(), Yes: args[1] == "on"}, nil)
}

func allowControl(p *profile.Profile, args []string) error {
	if len(args) != 2 || args[1] != "on" && args[1] != "off" {
		return errors.New("usage: control DEVICE on|off")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	return app.Ask(p, app.Request{Do: "control.allow", ID: id.Onion(), Yes: args[1] == "on"}, nil)
}

func beside(p *profile.Profile, args []string) error {
	if len(args) != 2 {
		return errors.New("usage: beside DEVICE left|right|above|below|off")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	side := args[1]
	if side == "off" {
		side = ""
	}
	return app.Ask(p, app.Request{Do: "share", ID: id.Onion(), Side: side}, nil)
}

func call(p *profile.Profile, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: call DEVICE NUMBER|answer|reject|mute|end")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	r := app.Request{Do: "call.do", ID: id.Onion(), Action: args[1]}
	if !app.IsCallAction(r.Action) {
		r.Action, r.Number = "dial", strings.Join(args[1:], "")
	}
	return app.Ask(p, r, nil)
}

func find(p *profile.Profile, args []string) error {
	if len(args) == 0 || len(args) > 2 || len(args) == 2 && args[1] != "stop" {
		return errors.New("usage: find DEVICE [stop]")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	return app.Ask(p, app.Request{Do: "find", ID: id.Onion(), Yes: len(args) == 1}, nil)
}

// notifications lists those of the apps on a phone, or does something with one.
func notifications(p *profile.Profile, args []string) error {
	usage := errors.New("usage: notifications DEVICE [dismiss NUMBER | reply NUMBER TEXT | press NUMBER BUTTON]")
	if len(args) == 0 {
		return usage
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	var s app.State
	if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
		return err
	}
	i := slices.IndexFunc(s.Devices, func(d app.Device) bool { return d.ID == id.Onion() })
	if i < 0 || !s.Devices[i].Mirrors {
		return errors.New("that device is not connected, or does not show its notifications here")
	}
	l := s.Devices[i].Notes
	if len(args) == 1 {
		for i, n := range l {
			fmt.Printf("%d  %s  %s: %s\n", i+1, time.UnixMilli(n.Time).Format("15:04"), n.App, strings.Join(strings.Fields(n.Title+"  "+n.Text), " "))
			for _, b := range n.Buttons {
				if b != "" {
					fmt.Printf("   [%s]\n", b)
				}
			}
		}
		return nil
	}
	if len(args) < 3 {
		return usage
	}
	n, err := strconv.Atoi(args[2])
	if err != nil || n < 1 || n > len(l) {
		return errors.New("there is no such number")
	}
	r := app.Request{ID: id.Onion(), Key: l[n-1].Key}
	switch {
	case args[1] == "dismiss" && len(args) == 3:
		r.Do = "mirror.dismiss"
	case args[1] == "reply" && len(args) > 3:
		r.Do, r.Text = "mirror.reply", strings.Join(args[3:], " ")
	case args[1] == "press" && len(args) > 3:
		r.Do, r.Text = "mirror.press", strings.Join(args[3:], " ")
	default:
		return usage
	}
	return app.Ask(p, r, nil)
}

// speaker shows or changes the loudspeakers of a device.
func speaker(p *profile.Profile, r app.Request, l []sound.Speaker, args []string, usage error) error {
	if len(args) == 1 && args[0] == "speaker" {
		for _, s := range l {
			used, silent := " ", ""
			if s.Used {
				used = "*"
			}
			if s.Silent {
				silent = ", silent"
			}
			fmt.Printf("%s %s, %d %%%s\n", used, s.Name, s.Volume, silent)
		}
		return nil
	}
	i := slices.IndexFunc(l, func(s sound.Speaker) bool { return s.Used })
	switch {
	case args[0] == "speaker":
		name := strings.Join(args[1:], " ")
		r.Action = "speaker"
		i = slices.IndexFunc(l, func(s sound.Speaker) bool { return strings.EqualFold(s.Name, name) || s.ID == name })
	case args[0] == "loud" && len(args) == 2:
		n, err := strconv.Atoi(strings.TrimSuffix(args[1], "%"))
		if err != nil {
			return usage
		}
		r.Action, r.Value = "loud", n
	case args[0] == "silent" && len(args) == 1:
		r.Action, r.Value = "silent", 1
	case args[0] == "heard" && len(args) == 1:
		r.Action = "silent"
	default:
		return usage
	}
	if i < 0 {
		return errors.New("there is no such loudspeaker, or it is not shown here")
	}
	r.Key = l[i].ID
	return app.Ask(p, r, nil)
}

// control shows what plays on a device, or controls the first player there.
func control(p *profile.Profile, args []string) error {
	usage := errors.New("usage: media DEVICE [on|off | play | next | previous | volume PERCENT | jump MIN:SEC |\n       speaker [NAME] | loud PERCENT | silent | heard]")
	if len(args) == 0 {
		return usage
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	r := app.Request{Do: "media.do", ID: id.Onion()}
	if len(args) == 2 && (args[1] == "on" || args[1] == "off") {
		r.Do, r.Yes = "media.allow", args[1] == "on"
		return app.Ask(p, r, nil)
	}
	var s app.State
	if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
		return err
	}
	var l []app.Player
	var speakers []sound.Speaker
	for _, d := range s.Devices {
		if d.ID == r.ID {
			l, speakers = d.Players, d.Speakers
		}
	}
	if len(args) == 1 {
		for _, x := range l {
			state := "paused"
			if x.Playing {
				state = "playing"
			}
			if x.Length > 0 {
				state += fmt.Sprintf(" (%d:%02d of %d:%02d)", x.Position/60, x.Position%60, x.Length/60, x.Length%60)
			}
			fmt.Printf("%s, %s: %s  %s\n", x.Name, state, x.Title, x.Artist)
		}
		return nil
	}
	if args[1] == "speaker" || args[1] == "loud" || args[1] == "silent" || args[1] == "heard" {
		return speaker(p, r, speakers, args[1:], usage)
	}
	if len(l) == 0 {
		return errors.New("nothing plays there, or it is not shown here")
	}
	r.Key, r.Action = l[max(0, slices.IndexFunc(l, func(x app.Player) bool { return x.Playing }))].ID, args[1]
	switch {
	case r.Action == "volume" && len(args) == 3:
		if r.Value, err = strconv.Atoi(strings.TrimSuffix(args[2], "%")); err != nil {
			return usage
		}
	case r.Action == "jump" && len(args) == 3:
		r.Action = "seek"
		for _, x := range strings.Split(args[2], ":") {
			n, err := strconv.Atoi(x)
			if err != nil || n < 0 {
				return usage
			}
			r.Value = 60*r.Value + n
		}
	case len(args) != 2 || !slices.Contains([]string{"play", "next", "previous"}, r.Action):
		return usage
	}
	return app.Ask(p, r, nil)
}

// commands lists what other devices may run here, or changes that.
func commands(p *profile.Profile, args []string) error {
	var s app.State
	if len(args) == 0 {
		if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
			return err
		}
		for _, c := range s.Commands {
			fmt.Printf("%s: %s\n", c.Name, c.Line)
		}
		for _, d := range s.Devices {
			if d.MayRun {
				fmt.Println("allowed for", d.Name)
			}
		}
		return nil
	}
	r := app.Request{}
	switch {
	case args[0] == "add" && len(args) > 2:
		r.Do, r.Name, r.Text = "command.set", args[1], strings.Join(args[2:], " ")
	case args[0] == "remove" && len(args) == 2:
		r.Do, r.Name = "command.set", args[1]
	case (args[0] == "allow" || args[0] == "deny") && len(args) == 2:
		id, err := deviceNamed(p, args[1])
		if err != nil {
			return err
		}
		r.Do, r.ID, r.Yes = "commands.allow", id.Onion(), args[0] == "allow"
	default:
		return errors.New("usage: commands [add NAME LINE | remove NAME | allow DEVICE | deny DEVICE]")
	}
	return app.Ask(p, r, nil)
}

func do(p *profile.Profile, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: do DEVICE [NAME]")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	if len(args) > 1 {
		return app.Ask(p, app.Request{Do: "command.run", ID: id.Onion(), Name: strings.Join(args[1:], " ")}, nil)
	}
	var s app.State
	if err := app.Ask(p, app.Request{Do: "state"}, &s); err != nil {
		return err
	}
	for _, d := range s.Devices {
		if d.ID == id.Onion() {
			fmt.Println(strings.Join(d.Commands, "\n"))
		}
	}
	return nil
}

func soundOf(p *profile.Profile, args []string) error {
	if len(args) == 2 && args[0] == "quiet" && (args[1] == "on" || args[1] == "off") {
		return app.Ask(p, app.Request{Do: "sound.quiet", Yes: args[1] == "on"}, nil)
	}
	if len(args) != 2 {
		return errors.New("usage: sound DEVICE play|give|stop|allow|deny, or sound quiet on|off")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	r := app.Request{Do: "sound", ID: id.Onion(), Action: args[1]}
	if args[1] == "allow" || args[1] == "deny" {
		r.Do, r.Yes = "sound.allow", args[1] == "allow"
	}
	return app.Ask(p, r, nil)
}

func text(p *profile.Profile, args []string) error {
	if len(args) < 3 {
		return errors.New("usage: text DEVICE NUMBER TEXT")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	return app.Ask(p, app.Request{Do: "text", ID: id.Onion(), Number: args[1], Text: strings.Join(args[2:], " ")}, nil)
}

func texts(p *profile.Profile, args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return errors.New("usage: texts DEVICE [THREAD|on|off]")
	}
	id, err := deviceNamed(p, args[0])
	if err != nil {
		return err
	}
	r := app.Request{Do: "texts", ID: id.Onion()}
	if len(args) == 2 {
		if r.Key = args[1]; r.Key == "on" || r.Key == "off" {
			return app.Ask(p, app.Request{Do: "texts.allow", ID: r.ID, Yes: r.Key == "on"}, nil)
		}
	}
	var l []app.PhoneText
	if err := app.Ask(p, r, &l); err != nil {
		return err
	}
	for _, t := range slices.Backward(l) {
		who, thread := cmp.Or(t.Name, t.Number), ""
		if t.Mine {
			who = "to " + who
		}
		if r.Key == "" {
			who, thread = cmp.Or(t.Group, who), "["+t.Thread+"]  "
		}
		text := t.Text
		for range t.Pictures {
			text += " [picture]"
		}
		for _, f := range t.Files {
			text += " [" + f + "]"
		}
		fmt.Printf("%s  %s%s: %s\n", time.UnixMilli(t.Time).Format("2006-01-02 15:04"), thread, who, strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n    "))
	}
	return nil
}

func people(p *profile.Profile, args []string) error {
	var l []app.Person
	if err := app.Ask(p, app.Request{Do: "people", Text: strings.Join(args, " ")}, &l); err != nil {
		return err
	}
	for _, x := range l {
		fmt.Printf("%s  %s  %s\n", x.Number, x.Name, x.Kind)
	}
	return nil
}
