// Package profile manages a profile: one device identity, the devices it
// trusts, and its data. Separate profiles are separate identities.
package profile

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/gofrs/flock"
	"golang.org/x/crypto/ssh"

	"personalsync/identity"
	"personalsync/vault"
)

// ErrTrusted means that a device was trusted before.
var ErrTrusted = errors.New("already trusted")

// ErrInUse means another process is running with this profile.
var ErrInUse = errors.New("profile is already in use")

const (
	keyFile   = "device_key"
	peersFile = "trusted_devices"
	lockFile  = "lock"
	newLock   = "lock_new" // for settle
	passFile  = "app_password"
	nameFile  = "device_name"
)

type Profile struct {
	mailMu  sync.Mutex
	Dir     string // Place.Data
	State   string
	Runtime string
	Key     ed25519.PrivateKey
	ID      identity.ID

	// Warning is why the key store could not be used, if it was tried. The
	// profile works without it.
	Warning error

	mu    sync.Mutex // for changing files
	peers changes
	vault atomic.Pointer[vault.Vault] // nil if nothing is encrypted

	place Place
	keys  Keys
}

// Peer is a trusted device.
type Peer struct {
	ID   identity.ID
	Name string
}

// Open loads the profile that is all in dir, creating it if needed.
func Open(dir string) (*Profile, error) { return OpenAt(At(dir)) }

// OpenAt loads a profile, creating the folders and key if needed.
func OpenAt(where Place) (*Profile, error) { return OpenWith(where, Keys{}) }

// OpenWith is OpenAt for a profile that may be protected.
func OpenWith(where Place, keys Keys) (*Profile, error) {
	p := &Profile{Dir: where.Data, State: where.State, Runtime: where.Runtime, place: where, keys: keys}
	var err error
	for _, d := range []*string{&p.Dir, &p.State, &p.Runtime} {
		if *d, err = filepath.Abs(*d); err != nil {
			return nil, err
		}
		if err = os.MkdirAll(*d, 0o700); err != nil {
			return nil, err
		}
	}
	if err := p.unlock(); err != nil {
		return nil, err
	}
	p.Key, err = p.loadKey()
	if errors.Is(err, fs.ErrNotExist) {
		if err = p.createKey(); err == nil {
			p.Key, err = p.loadKey()
		}
	}
	if err != nil {
		return nil, fmt.Errorf("device key: %w", err)
	}
	copy(p.ID[:], p.Key.Public().(ed25519.PublicKey))
	return p, nil
}

func (p *Profile) path(name string) string { return filepath.Join(p.Dir, name) }

func (p *Profile) loadKey() (ed25519.PrivateKey, error) {
	b, err := p.ReadSecret(keyFile)
	if err != nil {
		return nil, err
	}
	k, err := ssh.ParseRawPrivateKey(b)
	if err != nil {
		return nil, err
	}
	ek, ok := k.(*ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("not an ed25519 key")
	}
	return *ek, nil
}

// createKey writes a complete key file, never replacing an existing one.
func (p *Profile) createKey() error {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	b, err := EncodeKey(k)
	if err != nil {
		return err
	}
	return p.newSecret(keyFile, b)
}

// settle moves the complete file tmp to name, unless that exists: two programs
// starting at once must agree. Android does not allow hard links, which would
// do this without a lock.
func (p *Profile) settle(tmp, name string) error {
	l := flock.New(p.path(newLock))
	if err := l.Lock(); err != nil {
		return err
	}
	defer l.Close()
	if _, err := os.Lstat(p.path(name)); !errors.Is(err, fs.ErrNotExist) {
		return err // nil if it exists
	}
	return os.Rename(tmp, p.path(name))
}

// Signer returns the device key for use with SSH.
func (p *Profile) Signer() (ssh.Signer, error) { return ssh.NewSignerFromKey(p.Key) }

// Lock claims the profile for a running program until unlock is called.
func (p *Profile) Lock() (unlock func() error, err error) {
	if unlock, err = p.lock(); err == nil {
		if err = p.settled(); err != nil {
			unlock()
		}
	}
	return unlock, err
}

func (p *Profile) lock() (unlock func() error, err error) {
	l := flock.New(p.path(lockFile))
	ok, err := l.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrInUse
	}
	return l.Unlock, nil
}

// Peers reads the trusted devices. The file uses the authorized_keys format,
// one "ssh-ed25519 KEY name" per line. It is read every time so that changes
// apply to a running program. A bad line is an error rather than ignored.
func (p *Profile) Peers() ([]Peer, error) {
	b, err := os.ReadFile(p.path(peersFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var peers []Peer
	for i, line := range bytes.Split(b, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		peer, err := ParsePeer(string(line))
		if err != nil {
			return nil, fmt.Errorf("%s line %d: %w", peersFile, i+1, err)
		}
		peers = append(peers, peer)
	}
	return peers, nil
}

// ParsePeer parses "ssh-ed25519 KEY name".
func ParsePeer(line string) (Peer, error) {
	k, name, opts, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return Peer{}, err
	}
	if len(opts) > 0 || len(bytes.TrimSpace(rest)) > 0 {
		return Peer{}, errors.New("expected only a key and a name")
	}
	id, err := identity.FromSSH(k)
	return Peer{ID: id, Name: name}, err
}

// Trusted reports whether id is a trusted device. It refuses if in doubt.
func (p *Profile) Trusted(id identity.ID) bool {
	peers, err := p.Peers()
	if err != nil {
		return false
	}
	for _, q := range peers {
		if q.ID == id {
			return true
		}
	}
	return false
}

// changes is closed and made again when something changes.
type changes struct {
	mu sync.Mutex
	c  chan struct{}
}

func (c *changes) wait() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.c == nil {
		c.c = make(chan struct{})
	}
	return c.c
}

func (c *changes) tell() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.c != nil {
		close(c.c)
		c.c = nil
	}
}

// PeersChanged returns a channel that is closed when this program changes what Peers
// returns.
func (p *Profile) PeersChanged() <-chan struct{} { return p.peers.wait() }

// Trust adds a device.
func (p *Profile) Trust(peer Peer) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if peer.ID == p.ID {
		return errors.New("that is this device's own key")
	}
	if strings.ContainsAny(peer.Name, "\r\n") {
		return errors.New("name must be a single line")
	}
	peers, err := p.Peers()
	if err != nil {
		return err
	}
	for _, q := range peers {
		if q.ID == peer.ID {
			return fmt.Errorf("%w as %q", ErrTrusted, q.Name)
		}
	}
	f, err := os.OpenFile(p.path(peersFile), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	line := strings.TrimSpace(peer.ID.String()+" "+peer.Name) + "\n"
	// A hand-edited file may lack a final newline.
	if st, serr := f.Stat(); serr == nil && st.Size() > 0 {
		last := make([]byte, 1)
		if _, rerr := f.ReadAt(last, st.Size()-1); rerr == nil && last[0] != '\n' {
			line = "\n" + line
		}
	}
	_, err = f.WriteString(line)
	err = errors.Join(err, f.Close())
	p.peers.tell()
	return err
}

// AppPassword returns the password that programs on this device use to reach
// the profile's calendars and contacts, making one the first time.
func (p *Profile) AppPassword() (string, error) {
	for range 2 {
		b, err := p.ReadSecret(passFile)
		if s := strings.TrimSpace(string(b)); err == nil && s != "" {
			return s, nil
		} else if err == nil {
			return "", fmt.Errorf("%s is empty: delete it to get a new password", p.path(passFile))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		// This changes nothing if another process was first.
		if err := p.newSecret(passFile, []byte(rand.Text()+"\n")); err != nil {
			return "", err
		}
	}
	return "", errors.New("cannot create the app password")
}

// Untrust removes a device. Other lines and comments stay.
func (p *Profile) Untrust(id identity.ID) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, err := os.ReadFile(p.path(peersFile))
	if err != nil {
		return err
	}
	var keep []string
	for line := range strings.Lines(string(b)) {
		if q, err := ParsePeer(strings.TrimSpace(line)); err == nil && q.ID == id {
			continue
		}
		keep = append(keep, line)
	}
	err = p.replace(peersFile, strings.Join(keep, ""))
	p.peers.tell()
	return err
}

// Name is what other devices call this one when they pair.
func (p *Profile) Name() string {
	if b, err := os.ReadFile(p.path(nameFile)); err == nil {
		if s := CleanName(string(b)); s != "" {
			return s
		}
	}
	host, _ := os.Hostname()
	if s := CleanName(host); s != "" {
		return s
	}
	return "device"
}

// SetName changes Name.
func (p *Profile) SetName(name string) error {
	if name = CleanName(name); name == "" {
		return errors.New("empty name")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.replace(nameFile, name+"\n")
}

// CleanName makes a name that came from elsewhere safe to store and show.
func CleanName(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))), " ")
	if r := []rune(s); len(r) > 40 {
		s = strings.TrimSpace(string(r[:40]))
	}
	return s
}

// Load reads a JSON file of this device's own, which is not synced. It leaves v
// alone if there is none yet.
func (p *Profile) Load(name string, v any) error {
	b, err := os.ReadFile(p.path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", p.path(name), err)
	}
	return nil
}

// Save writes a file for Load.
func (p *Profile) Save(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return p.replace(name, string(b)+"\n")
}

func (p *Profile) replace(name, content string) error {
	tmp, err := p.temp(name, content)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, p.path(name))
}

// temp writes a complete temporary file, that only the user can read.
func (p *Profile) temp(name, content string) (string, error) {
	tmp, err := os.CreateTemp(p.Dir, name+"-*")
	if err != nil {
		return "", err
	}
	_, err = tmp.WriteString(content)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}
