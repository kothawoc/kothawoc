// Package account keeps the settings of mail accounts elsewhere: where to
// fetch from, and how to send.
package account

import (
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

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/mail"
	"personalsync/store"
)

// Account is a mail account elsewhere. It is kept in a synced file, so that
// every device can use it. The password is in a file of its own.
type Account struct {
	Name string `json:"-"`
	User string `json:"user"`

	// For fetching. Without a protocol the account is only for sending.
	Protocol string   `json:"protocol,omitempty"` // "imap" or "pop3"
	Server   string   `json:"server,omitempty"`   // host:port
	Security string   `json:"security,omitempty"` // "tls", "starttls", or "none" on this device only
	Folders  []Folder `json:"folders,omitempty"`  // IMAP only
	// Days limits fetching to mail that is not older. 0 is no limit.
	Days int `json:"days,omitempty"`

	// Back is since when moving, reading and deleting is sent back to the provider,
	// in milliseconds as in the records of files. 0 is not at all. IMAP only.
	Back int64 `json:"back,omitempty"`

	// Tor connects through it, for both, and not at all without it.
	Tor bool `json:"tor,omitempty"`

	// For sending. Without a server the account is only for fetching.
	Send Send `json:"send,omitzero"`
	// Addresses are the ones to send from with this account. "*@example.org"
	// stands for all in a domain.
	Addresses []string `json:"addresses,omitempty"`

	// Holder, if set, is the only device that has the password, so it alone
	// fetches and sends. Then it is not in a synced file.
	Holder identity.ID `json:"holder,omitzero"`

	Password string `json:"-"` // empty if there is a Holder, see Unlock
}

// Send says how to send.
type Send struct {
	Server   string `json:"server"`
	Security string `json:"security"`
	Unsigned bool   `json:"unsigned,omitempty"` // do not sign with the device key
	// Device is the only one that sends for this account, such as a desktop at
	// home. If empty, mail leaves from the device it was written on.
	Device identity.ID `json:"device,omitzero"`
}

// Folder says where the mail in a folder goes.
type Folder struct {
	Remote string `json:"remote"`
	Local  string `json:"local"`
}

const (
	// Configs is the folder with a file for each account.
	Configs = "config/mail"
	secrets = "secrets/mail"
)

var goodName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// Check looks for mistakes in the settings.
func (a Account) Check() error {
	switch {
	case !goodName.MatchString(a.Name):
		return fmt.Errorf("account name %q: use up to 40 lower-case letters, digits, - and _", a.Name)
	case a.User == "" || strings.ContainsAny(a.User+a.Password, "\r\n\x00"):
		return errors.New("bad user name or password")
	case a.Protocol == "" && a.Send.Server == "":
		return errors.New("neither for fetching nor for sending")
	case a.Protocol != "" && a.Protocol != "imap" && a.Protocol != "pop3":
		return fmt.Errorf("unknown protocol %q", a.Protocol)
	case a.Protocol == "pop3" && a.Security == "starttls":
		return errors.New("STARTTLS is not supported with POP3")
	case a.Protocol == "imap" && len(a.Folders) == 0:
		return errors.New("no folders")
	case a.Back != 0 && a.Protocol != "imap":
		return errors.New("changes can only be sent back with IMAP")
	case a.Days < 0:
		return errors.New("the number of days cannot be negative")
	case a.Tor && (a.Security == "none" || a.Send.Security == "none"):
		return errors.New("Tor cannot reach a server on this device")
	case a.Send.Server != "" && len(a.Addresses) == 0:
		return errors.New("no address to send from")
	}
	if a.Protocol != "" {
		if err := checkServer(a.Server, a.Security); err != nil {
			return err
		}
	}
	if a.Send.Server != "" {
		if err := checkServer(a.Send.Server, a.Send.Security); err != nil {
			return err
		}
	}
	for _, f := range a.Folders {
		if f.Remote == "" {
			return errors.New("folder without a name")
		}
		if err := mail.CheckFolder(f.Local); err != nil {
			return err
		}
	}
	for _, s := range a.Addresses {
		if _, _, ok := split(s); !ok {
			return fmt.Errorf("bad address %q", s)
		}
	}
	return nil
}

func checkServer(server, security string) error {
	host, _, err := net.SplitHostPort(server)
	ip, _ := netip.ParseAddr(host)
	switch {
	case err != nil || host == "":
		return fmt.Errorf("server %q must be HOST:PORT", server)
	case security == "none" && !ip.IsLoopback():
		return errors.New("the password would be sent unencrypted; that is only allowed to 127.0.0.1")
	case security != "none" && security != "tls" && security != "starttls":
		return fmt.Errorf("unknown security %q", security)
	}
	return nil
}

// Source identifies the account in the names of messages. It does not depend
// on the name, so that adding it again does not fetch everything twice.
func (a Account) Source() string {
	host, _, _ := net.SplitHostPort(a.Server)
	return strings.ToLower(a.User + "\n" + host)
}

// ID is short and does not change with the settings.
func (a Account) ID() string {
	h := sha256.Sum256([]byte(a.Protocol + "\n" + a.Source()))
	return hex.EncodeToString(h[:8])
}

// Read reads one account. read returns a file's content.
func Read(name string, read func(string) ([]byte, error)) (a Account, err error) {
	b, err := read(path.Join(Configs, name+".json"))
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(b, &a); err != nil {
		return a, err
	}
	if a.Name = name; a.Holder != (identity.ID{}) {
		return a, a.Check()
	}
	b, err = read(path.Join(secrets, name))
	if err != nil {
		return a, fmt.Errorf("password: %w", err)
	}
	a.Password = strings.TrimRight(string(b), "\r\n")
	return a, a.Check()
}

// Unlock adds the password if only this device has it. get reads it.
func (a Account) Unlock(self identity.ID, get func(name string) (string, error)) (Account, error) {
	switch {
	case a.Holder == (identity.ID{}):
		return a, nil
	case a.Holder != self:
		return a, fmt.Errorf("only another device has the password of account %s", a.Name)
	case get == nil:
		return a, errors.New("no access to passwords")
	}
	var err error
	a.Password, err = get(a.Name)
	return a, err
}

// Load, Save and Remove work on the synced folder from outside. A running
// program notices the changed files.

// Load reads all accounts. Ones that cannot be used are
// in err.
func Load(d disk.FS) (list []Account, err error) {
	files, err := d.ReadDir(Configs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok {
			continue
		}
		a, e := Read(name, func(p string) ([]byte, error) { return disk.ReadFile(d, p) })
		if e != nil {
			err = errors.Join(err, fmt.Errorf("account %s: %w", name, e))
			continue
		}
		list = append(list, a)
	}
	return list, err
}

// Save adds or replaces an account. If it has a Holder there is no password to
// save, and one that was synced before is removed.
func Save(d disk.FS, a Account, password string) error {
	a.Password = password
	held := a.Holder != (identity.ID{})
	if password == "" && !held {
		return errors.New("no password")
	}
	if err := a.Check(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(a, "", " ")
	if err != nil {
		return err
	}
	if held {
		if err := disk.Put(d, ".sync", path.Join(Configs, a.Name+".json"), append(b, '\n')); err != nil {
			return err
		}
		return forget(d, a.Name)
	}
	return errors.Join(
		disk.Put(d, ".sync", path.Join(secrets, a.Name), []byte(password+"\n")), // first, so that it is there for the other
		disk.Put(d, ".sync", path.Join(Configs, a.Name+".json"), append(b, '\n')))
}

// Remove forgets an account. Mail that was fetched stays.
func Remove(d disk.FS, name string) error {
	if !goodName.MatchString(name) {
		return fs.ErrNotExist
	}
	return errors.Join(d.Remove(path.Join(Configs, name+".json")), forget(d, name))
}

func forget(d disk.FS, name string) error {
	if err := d.Remove(path.Join(secrets, name)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// All reads the accounts from a running store. bad is called for ones that
// cannot be used.
func All(files *store.Store, bad func(name string, err error)) (list []Account) {
	for _, r := range files.List(Configs) {
		name, ok := strings.CutSuffix(path.Base(r.Path), ".json")
		if !ok || path.Dir(r.Path) != Configs {
			continue
		}
		a, err := Read(name, func(p string) ([]byte, error) {
			b, _, err := files.Read(p)
			return b, err
		})
		if err != nil {
			bad(name, err)
			continue
		}
		list = append(list, a)
	}
	return list
}

// Endpoint completes a server that was typed in. If there is no port it gets
// tlsPort, or openPort if the security is "starttls" or "none". Without a
// security, the usual one for the port is chosen.
func Endpoint(s, security, tlsPort, openPort string) (server, sec string) {
	s = strings.TrimSpace(s)
	_, port, err := net.SplitHostPort(s)
	if err != nil {
		port = tlsPort
		if security == "starttls" || security == "none" {
			port = openPort
		}
		s = net.JoinHostPort(strings.Trim(s, "[]"), port)
	}
	if security == "" {
		security = "tls"
		if port == "143" || port == "587" {
			security = "starttls"
		}
	}
	return s, security
}
