package app

import (
	"errors"
	"fmt"
	"slices"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/mail/account"
	"personalsync/profile"
)

// OnlyHere makes this device the only one with the password of an account, or
// gives it to the others again.
func OnlyHere(p *profile.Profile, d disk.FS, name string, only bool) error {
	list, err := account.Load(d)
	i := slices.IndexFunc(list, func(x account.Account) bool { return x.Name == name })
	if i < 0 {
		return errors.Join(fmt.Errorf("no usable account %q", name), err)
	}
	x := list[i]
	if x.Holder != (identity.ID{}) && x.Holder != p.ID {
		return fmt.Errorf("only %s has the password, so this can only be changed there", DeviceName(p, x.Holder))
	}
	if only == (x.Holder == p.ID) {
		return nil
	}
	if only {
		return SaveAccount(p, d, x, x.Password, true)
	}
	password, err := p.MailPassword(name)
	if err != nil {
		return err
	}
	return SaveAccount(p, d, x, password, false)
}

// SaveAccount adds or replaces an account. With only, the password stays on this
// device.
func SaveAccount(p *profile.Profile, d disk.FS, x account.Account, password string, only bool) error {
	x.Holder = identity.ID{}
	if !only {
		return errors.Join(account.Save(d, x, password), p.SetMailPassword(x.Name, ""))
	}
	if password == "" {
		return errors.New("no password")
	}
	x.Password = password
	if err := x.Check(); err != nil {
		return err
	}
	if err := p.SetMailPassword(x.Name, password); err != nil {
		return err
	}
	x.Holder = p.ID
	return account.Save(d, x, "")
}

// forgetPasswords forgets those of accounts that were removed on other devices.
func (a *App) forgetPasswords() {
	list := account.All(a.files, func(string, error) {})
	err := a.Profile.KeepMailPasswords(func(name string) bool {
		if _, there := a.files.Stat(account.Configs + "/" + name + ".json"); !there {
			return false
		}
		i := slices.IndexFunc(list, func(x account.Account) bool { return x.Name == name })
		return i < 0 || list[i].Holder == a.Profile.ID // i < 0: it cannot be read now
	})
	if err != nil {
		a.log.Warn("passwords of mail accounts", "err", err)
	}
}
