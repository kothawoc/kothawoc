package app

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"

	"personalsync/profile"
)

// controlFile is a socket for the command line program to reach a running one,
// whether that has a user interface or not. Only this user can open it.
const controlFile = "control"

func (a *App) serveControl() {
	path := filepath.Join(a.Profile.Runtime, controlFile)
	os.Remove(path) // left by a crash; this profile is locked by us
	ln, err := net.Listen("unix", path)
	if err != nil { // such as a path that is too long
		a.log.Warn("commands cannot reach this program", "err", err)
		return
	}
	os.Chmod(path, 0o600)
	a.closer = append(a.closer, func() { ln.Close() })
	a.wg.Go(func() {
		<-a.ctx.Done()
		ln.Close()
	})
	a.wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				in := bufio.NewScanner(c)
				in.Buffer(nil, 1<<20)
				for in.Scan() {
					c.Write(append(a.CallJSON(in.Bytes()), '\n'))
				}
			}()
		}
	})
}

// ErrNotRunning means that no program is running with a profile.
var ErrNotRunning = errors.New("this needs the application or \"personalsync run\" to be running")

// Ask sends a request to the program that runs a profile. result may be nil.
func Ask(p *profile.Profile, r Request, result any) error {
	c, err := net.DialTimeout("unix", filepath.Join(p.Runtime, controlFile), 5*time.Second)
	if err != nil {
		return ErrNotRunning
	}
	defer c.Close()
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if _, err := c.Write(append(b, '\n')); err != nil {
		return err
	}
	var out struct {
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if err := json.NewDecoder(c).Decode(&out); err != nil {
		return err
	}
	if out.Error != "" {
		return errors.New(out.Error)
	}
	if result != nil {
		return json.Unmarshal(out.Result, result)
	}
	return nil
}
