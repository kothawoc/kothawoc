// Package fetch copies mail from accounts elsewhere into the synced files. It
// never changes anything on the other server.
package fetch

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"path"
	"regexp"
	"strings"

	"selfgroup/disk"
	"selfgroup/mail"
)

// Account is a mail account elsewhere. It is kept in a synced file, so that
// every device can fetch. The password is in a file of its own.
type Account struct {
	Name     string   `json:"-"`
	Protocol string   `json:"protocol"` // "imap" or "pop3"
	Server   string   `json:"server"`   // host:port
	Security string   `json:"security"` // "tls", "starttls", or "none" on this device only
	User     string   `json:"user"`
	Folders  []Folder `json:"folders,omitempty"` // IMAP only
	password string
}

// Folder says where the mail in a folder goes.
type Folder struct {
	Remote string `json:"remote"`
	Local  string `json:"local"`
}

const (
	configs = "config/mail"
	secrets = "secrets/mail"
)

var goodName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

func (a Account) check() error {
	host, _, err := net.SplitHostPort(a.Server)
	ip, _ := netip.ParseAddr(host)
	switch {
	case !goodName.MatchString(a.Name):
		return fmt.Errorf("account name %q: use up to 40 lower-case letters, digits, - and _", a.Name)
	case err != nil || host == "":
		return fmt.Errorf("server %q must be HOST:PORT", a.Server)
	case a.User == "" || strings.ContainsAny(a.User+a.password, "\r\n\x00"):
		return errors.New("bad user name or password")
	case a.Protocol != "imap" && a.Protocol != "pop3":
		return fmt.Errorf("unknown protocol %q", a.Protocol)
	case a.Protocol == "pop3" && a.Security == "starttls":
		return errors.New("STARTTLS is not supported with POP3")
	case a.Security == "none" && !ip.IsLoopback():
		return errors.New("the password would be sent unencrypted; that is only allowed to 127.0.0.1")
	case a.Security != "none" && a.Security != "tls" && a.Security != "starttls":
		return fmt.Errorf("unknown security %q", a.Security)
	case a.Protocol == "imap" && len(a.Folders) == 0:
		return errors.New("no folders")
	}
	for _, f := range a.Folders {
		if f.Remote == "" {
			return errors.New("folder without a name")
		}
		if err := mail.CheckFolder(f.Local); err != nil {
			return err
		}
	}
	return nil
}

// source identifies the account in the names of messages. It does not depend
// on the name, so that adding it again does not fetch everything twice.
func (a Account) source() string {
	host, _, _ := net.SplitHostPort(a.Server)
	return strings.ToLower(a.User + "\n" + host)
}

func (a Account) id() string {
	h := sha256.Sum256([]byte(a.Protocol + "\n" + a.source()))
	return hex.EncodeToString(h[:8])
}

// load reads one account.
func load(name string, read func(string) ([]byte, error)) (a Account, err error) {
	b, err := read(path.Join(configs, name+".json"))
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(b, &a); err != nil {
		return a, err
	}
	b, err = read(path.Join(secrets, name))
	if err != nil {
		return a, fmt.Errorf("password: %w", err)
	}
	a.Name, a.password = name, strings.TrimRight(string(b), "\r\n")
	return a, a.check()
}

// The functions below are for changing accounts from outside. A running
// program notices the changed files.

// Load reads the accounts in the synced folder. Ones that cannot be used are
// in err.
func Load(d disk.FS) (list []Account, err error) {
	files, err := d.ReadDir(configs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok {
			continue
		}
		a, e := load(name, func(p string) ([]byte, error) { return disk.ReadFile(d, p) })
		if e != nil {
			err = errors.Join(err, fmt.Errorf("account %s: %w", name, e))
			continue
		}
		list = append(list, a)
	}
	return list, err
}

// Save adds or replaces an account.
func Save(d disk.FS, a Account, password string) error {
	a.password = password
	if password == "" {
		return errors.New("no password")
	}
	if err := a.check(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(a, "", " ")
	if err != nil {
		return err
	}
	return errors.Join(
		put(d, ".sync", path.Join(secrets, a.Name), []byte(password+"\n")), // first, so that it is there for the other
		put(d, ".sync", path.Join(configs, a.Name+".json"), append(b, '\n')))
}

// Remove forgets an account. Mail that was fetched stays.
func Remove(d disk.FS, name string) error {
	if !goodName.MatchString(name) {
		return fs.ErrNotExist
	}
	return errors.Join(d.Remove(path.Join(configs, name+".json")), d.Remove(path.Join(secrets, name)))
}

// put writes a file in one go. tmp is a folder for the unfinished file.
func put(d disk.FS, tmp, name string, b []byte) (err error) {
	if err := d.MkdirAll(path.Dir(name)); err != nil {
		return err
	}
	t := path.Join(tmp, "new-"+rand.Text())
	f, err := d.Create(t)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		err = d.Rename(t, name)
	}
	if err != nil {
		d.Remove(t)
	}
	return err
}
