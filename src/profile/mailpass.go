package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
)

// mailPassFile has the passwords of mail accounts that only this device knows.
const mailPassFile = "mail_passwords"

func (p *Profile) mailPasswords() (map[string]string, error) {
	m := map[string]string{}
	b, err := p.ReadSecret(mailPassFile)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	} else if err != nil {
		return nil, err
	}
	return m, json.Unmarshal(b, &m)
}

// MailPassword returns the password of an account that only this device has.
func (p *Profile) MailPassword(account string) (string, error) {
	p.mailMu.Lock()
	defer p.mailMu.Unlock()
	m, err := p.mailPasswords()
	if err == nil && m[account] == "" {
		err = fmt.Errorf("the password of account %s is missing. Remove the account and add it again", account)
	}
	return m[account], err
}

// SetMailPassword keeps a password. An empty one forgets it.
func (p *Profile) SetMailPassword(account, password string) error {
	return p.changeMail(func(m map[string]string) { m[account] = password })
}

// KeepMailPasswords forgets the passwords of all other accounts.
func (p *Profile) KeepMailPasswords(wanted func(account string) bool) error {
	return p.changeMail(func(m map[string]string) {
		for name := range m {
			if !wanted(name) {
				m[name] = ""
			}
		}
	})
}

func (p *Profile) changeMail(f func(map[string]string)) error {
	p.mailMu.Lock()
	defer p.mailMu.Unlock()
	m, err := p.mailPasswords()
	if err != nil {
		return err
	}
	before, _ := json.Marshal(m)
	f(m)
	for name, v := range m {
		if v == "" {
			delete(m, name)
		}
	}
	b, err := json.Marshal(m)
	if err != nil || string(b) == string(before) {
		return err
	}
	return p.WriteSecret(mailPassFile, b)
}
