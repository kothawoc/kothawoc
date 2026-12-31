package app

import (
	"bytes"
	"cmp"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"personalsync/identity"
)

// commandService lets a device run commands on this one. It says only the name of
// one: what that does is written on this device, in a file that is not synced.
const commandService = "command@personalsync.v1"

const (
	mostCommands = 50
	commandWait  = 3 * time.Second // to see whether it fails; it may run on
)

// Command is a line for the shell, with a name.
type Command struct {
	Name string `json:"name"`
	Line string `json:"line"`
}

type commandMessage struct {
	Names []string `json:"names,omitempty"` // of those there are
	Run   string   `json:"run,omitempty"`   // or else, to run one
}

// setCommand adds a command, changes it, or removes it if there is no line.
func (a *App) setCommand(name, line string) error {
	if a.o.Run == nil {
		return errors.New("this device runs no commands")
	}
	name, line = clean(name, 60, false), strings.TrimSpace(line)
	if name == "" {
		return errors.New("it needs a name")
	}
	if len(line) > 4000 || strings.ContainsRune(line, 0) {
		return errors.New("that command is too long")
	}
	err := a.change(func(r *rules) error {
		i := slices.IndexFunc(r.Commands, func(c Command) bool { return c.Name == name })
		switch {
		case line == "" && i < 0:
			return errors.New("there is no such command")
		case line == "":
			r.Commands = slices.Delete(r.Commands, i, i+1)
		case i >= 0:
			r.Commands[i].Line = line
		case len(r.Commands) >= mostCommands:
			return errors.New("there are too many commands")
		default:
			r.Commands = append(r.Commands, Command{name, line})
		}
		return nil
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	to := slices.Clone(a.rules.Run)
	a.mu.Unlock()
	for _, id := range to {
		a.tellCommands(id)
	}
	return nil
}

// allowCommands lets a device run all the commands.
func (a *App) allowCommands(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if a.o.Run == nil && yes {
		return errors.New("this device runs no commands")
	}
	err := a.change(func(r *rules) error { r.Run = listed(r.Run, id, yes); return nil })
	if err == nil {
		a.tellCommands(id)
	}
	return err
}

func (a *App) tellCommands(id string) {
	d, err := identity.ParseOnion(id)
	if err != nil {
		return
	}
	a.soon("commands "+id, func() {
		var m commandMessage
		a.mu.Lock()
		if slices.Contains(a.rules.Run, id) {
			for _, c := range a.rules.Commands {
				m.Names = append(m.Names, c.Name)
			}
		}
		a.mu.Unlock()
		if err := a.tell(d, commandService, m); err != nil && !errors.Is(err, errAway) {
			a.log.Info("commands not shown", "device", d.Fingerprint(), "err", err)
		}
	})
}

func (a *App) receiveCommand(from identity.ID, m commandMessage) error {
	id := from.Onion()
	if m.Run == "" {
		var l []string
		for _, n := range m.Names[:min(len(m.Names), mostCommands)] {
			l = append(l, clean(n, 60, false))
		}
		a.mu.Lock()
		a.commands[id] = l
		a.mu.Unlock()
		a.changed()
		return nil
	}
	a.mu.Lock()
	allowed := slices.Contains(a.rules.Run, id)
	i := slices.IndexFunc(a.rules.Commands, func(c Command) bool { return c.Name == m.Run })
	var line string
	if i >= 0 {
		line = a.rules.Commands[i].Line
	}
	a.mu.Unlock()
	if !allowed || a.o.Run == nil {
		return errors.New("it has to be allowed there first, in what it shows about this device")
	}
	if line == "" {
		return errors.New("there is no such command")
	}
	a.log.Info("runs a command", "device", from.Fingerprint(), "name", m.Run)
	return a.o.Run(line)
}

// runThere runs a command of another device.
func (a *App) runThere(id, name string) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if name == "" {
		return errors.New("there is no such command")
	}
	d, _ := identity.ParseOnion(id)
	return a.named(d, a.tell(d, commandService, commandMessage{Run: name}))
}

// RunCommand is for Options.Run. The command goes on if it takes long, also when
// this program ends.
func RunCommand(line string) error {
	c := exec.Command("/bin/sh", "-c", line)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// A file and not a buffer: programs that it leaves behind would keep Wait from
	// ending, and lose their output when this program ends.
	out, err := tempFile()
	if err != nil {
		return err
	}
	defer out.Close()
	c.Stderr = out
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err = <-done:
	case <-time.After(commandWait):
		return nil
	}
	if err == nil {
		return nil
	}
	b := make([]byte, 400)
	n, _ := out.ReadAt(b, 0)
	said, _, _ := bytes.Cut(bytes.TrimSpace(b[:n]), []byte("\n"))
	return errors.New("the command failed: " + cmp.Or(string(said), err.Error()))
}

func (a *App) allowsRun(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.rules.Run, id)
}

// tempFile has no name, so it goes away with its last user.
func tempFile() (*os.File, error) {
	f, err := os.CreateTemp("", "personalsync-command-*")
	if err == nil {
		os.Remove(f.Name())
	}
	return f, err
}
