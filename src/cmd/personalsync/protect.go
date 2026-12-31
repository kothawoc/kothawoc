package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"personalsync/app"
	"personalsync/profile"
	"personalsync/vault"
)

// credential is the name that a systemd service can give the recovery code,
// with LoadCredential= or LoadCredentialEncrypted=.
const credential = "personalsync-code"

// keys finds out how to unlock the profile. It is protected by itself when run
// starts in a desktop session, unless it is in a folder of its own.
func keys(keyFile string, protect bool) (k profile.Keys, file string, err error) {
	k.Store = vault.System()
	k.Protect = protect && (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "")
	file = keyFile
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); file == "" && dir != "" {
		if f := filepath.Join(dir, credential); exists(f) {
			file = f
		}
	}
	if file == "" {
		return k, "", nil
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return k, file, nil // "code" makes it
	}
	if k.Code = strings.TrimSpace(string(b)); err == nil && k.Code == "" {
		err = fmt.Errorf("%s is empty", file)
	}
	return k, file, err
}

func exists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}

// status tells how a profile is protected, and whether it is running.
func status(p *profile.Profile) (s app.Protection, running bool, err error) {
	var st app.State
	err = app.Ask(p, app.Request{Do: "state"}, &st)
	if errors.Is(err, app.ErrNotRunning) {
		return app.Protection{Protection: p.Protection()}, false, nil
	}
	return st.Protection, true, err
}

func protect(p *profile.Profile, args []string) error {
	s, running, err := status(p)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		say := func(on bool, yes, no string) {
			if on {
				fmt.Println(yes)
			} else {
				fmt.Println(no)
			}
		}
		say(s.KeyStore || s.Code, "The device key and passwords are encrypted.", "The device key and passwords are not encrypted.")
		say(s.KeyStore, "The system's key store unlocks them.", "The system's key store is not used.")
		say(s.Code, "There is a recovery code.", "There is no recovery code.")
		say(s.Encrypted, "All files are encrypted.", "The files are not encrypted.")
		if s.Warning != "" {
			fmt.Println("Problem:", s.Warning)
		}
		return nil
	}
	on, err := onOff(args)
	if err != nil {
		return err
	}
	if running {
		if err := app.Ask(p, app.Request{Do: "protect", Yes: on}, nil); err != nil {
			return err
		}
		return wait(p, func(s app.Protection) bool { return s.KeyStore == on })
	}
	return alone(p, func() error {
		if on {
			return p.Protect(p.KeyStore())
		}
		return p.Unprotect()
	})
}

// newCode makes a recovery code, and writes it to file if there is one.
func newCode(p *profile.Profile, file string) error {
	s, running, err := status(p)
	if err != nil {
		return err
	}
	code := ""
	switch {
	case running && file != "":
		return errors.New("stop the running program first")
	case running:
		var r struct{ Code string }
		err = app.Ask(p, app.Request{Do: "code.new"}, &r)
		code = r.Code
	case !s.KeyStore && file == "":
		return errors.New("this device could not start by itself with only a code. Use \"personalsync protect on\" first, or a file for the code: personalsync -key-file FILE code")
	default:
		err = alone(p, func() (err error) {
			code, err = p.NewCode(func(code string) error {
				if file == "" {
					return nil
				}
				// The old one is needed until the new one works.
				f, err := os.OpenFile(file+".new", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
				if err != nil {
					return err
				}
				_, err = f.WriteString(code + "\n")
				return errors.Join(err, f.Sync(), f.Close())
			})
			if err == nil && file != "" {
				err = os.Rename(file+".new", file)
			}
			return err
		})
	}
	if err != nil {
		return err
	}
	fmt.Printf("Recovery code: %s\n", code)
	if file != "" {
		fmt.Printf("It is also in %s, which every command needs from now on: -key-file, or PERSONALSYNC_KEY_FILE.\n", file)
	}
	fmt.Println("Keep it somewhere safe, away from this device. Any earlier code no longer works.")
	return nil
}

func encrypt(p *profile.Profile, args []string, file string) error {
	on, err := onOff(args)
	if err != nil {
		return err
	}
	s, running, err := status(p)
	if err != nil {
		return err
	}
	if s.Encrypted == on {
		return nil
	}
	if on && !s.Code {
		if err := newCode(p, file); err != nil {
			return err
		}
	}
	if running {
		if err := app.Ask(p, app.Request{Do: "encrypt", Yes: on}, nil); err != nil {
			return err
		}
		return wait(p, func(s app.Protection) bool { return s.Encrypted == on })
	}
	return alone(p, func() error {
		if err := app.CanConvert(p, on); err != nil {
			return err
		}
		return app.Convert(p, on)
	})
}

// alone does something that must not happen while the program runs.
func alone(p *profile.Profile, f func() error) error {
	unlock, err := p.Lock()
	if err != nil {
		return err
	}
	return errors.Join(f(), unlock())
}

// wait for the running program to have made a change and started again.
func wait(p *profile.Profile, done func(app.Protection) bool) error {
	for gone := time.Now(); ; time.Sleep(300 * time.Millisecond) {
		var st app.State
		err := app.Ask(p, app.Request{Do: "state"}, &st)
		switch {
		case err == nil && done(st.Protection):
			return nil
		case err == nil && st.Protection.Warning != "":
			return errors.New(st.Protection.Warning)
		case err == nil:
			gone = time.Now()
		case time.Since(gone) > time.Minute:
			// Converting much takes longer, and is safe to leave alone.
			fmt.Println("It is still working on it. See \"personalsync protect\" later.")
			return nil
		}
	}
}

func onOff(args []string) (bool, error) {
	if len(args) != 1 || args[0] != "on" && args[0] != "off" {
		return false, errors.New(`expected "on" or "off"`)
	}
	return args[0] == "on", nil
}
