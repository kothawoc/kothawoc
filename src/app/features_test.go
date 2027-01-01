package app

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kothawoc/phone"
	"kothawoc/profile"
)

func TestFeatures(t *testing.T) {
	a := newDev(t, "a")
	reach := func(name string) bool {
		t.Helper()
		s := a.state()
		i := slices.IndexFunc(s.Services, func(x Service) bool { return x.Name == name })
		if i < 0 {
			return false
		}
		if s.Services[i].Problem != "" {
			t.Fatal(s.Services[i].Problem)
		}
		c, err := net.DialTimeout("tcp", s.Services[i].Addr, time.Second)
		if err != nil {
			return false
		}
		c.Close()
		return true
	}
	// Other addresses than a program of the user's may have.
	for _, p := range []*string{&a.o.IMAP, &a.o.SMTP, &a.o.DAV, &a.o.LDAP, &a.o.NNTP, &a.o.Matrix, &a.o.XMPP, &a.o.Syncthing} {
		*p = "127.0.0.1:0"
	}
	for _, name := range forPrograms {
		if reach(name) {
			t.Errorf("%s is on at the start", name)
		}
		var old string
		for range 2 { // mail has to work a second time
			ok(t, a.SetFeature(name, true))
			until(t, name, func() bool { return reach(name) })
			ok(t, a.SetFeature(name, true)) // no change
			s := a.state()
			old = s.Services[slices.IndexFunc(s.Services, func(x Service) bool { return x.Name == name })].Addr
			ok(t, a.SetFeature(name, false))
			if reach(name) || a.state().Features[name] {
				t.Errorf("%s is still on", name)
			}
			if c, err := net.DialTimeout("tcp", old, time.Second); err == nil {
				c.Close()
				t.Errorf("%s still accepts programs", name)
			}
		}
	}
	if err := a.SetFeature("nonsense", true); err == nil || !strings.Contains(err.Error(), "nonsense") {
		t.Error(err)
	}
	ok(t, a.SetFeature("lan", false))
	ok(t, a.SetFeature("dav", true))
	ok(t, a.Stop())
	if err := a.SetFeature("dav", false); err == nil {
		t.Error("switched after the end")
	}

	// It stays that way, unless the command line says otherwise.
	p := a.Profile
	on, err := SavedFeatures(p)
	ok(t, err)
	if on["imap"] || !on["dav"] || on["lan"] || !on["tor"] {
		t.Error(on)
	}
	b, err := Start(p, Options{LAN: true, DAV: "127.0.0.1:0", IMAP: "127.0.0.1:0", Must: map[string]bool{"lan": true}})
	ok(t, err)
	if s := (&dev{t: t, App: b}).state(); !s.Features["dav"] || s.Features["imap"] || !s.Features["lan"] {
		t.Error(s.Features)
	}
	ok(t, b.Stop())
	ok(t, os.WriteFile(filepath.Join(p.Dir, featuresFile), []byte("{"), 0o600))
	if b, err := Start(p, Options{}); err == nil {
		b.Stop()
		t.Error("damaged settings ignored")
	}
}

// With the local network switched off, links on it end and none are made.
func TestNoLAN(t *testing.T) {
	a, b := linked(t)
	ok(t, a.SetFeature("lan", false))
	until(t, "link ends", func() bool { return len(a.state().Devices[0].Via)+len(b.state().Devices[0].Via) == 0 })
}

type fakePhone struct{ opened, closed int }

func (f *fakePhone) Open() (phone.Info, error) { f.opened++; return phone.Info{}, nil }
func (f *fakePhone) Close() error              { f.closed++; return nil }
func (f *fakePhone) Query(string, []string, string, []string) ([]phone.Row, error) {
	return nil, errors.New("not allowed")
}
func (f *fakePhone) Apply(string, []phone.Op) ([]string, error) {
	return nil, errors.New("not allowed")
}
func (f *fakePhone) Photo(string) ([]byte, error) { return nil, nil }

func TestPhoneFeature(t *testing.T) {
	p, err := profile.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	o := Options{}
	a, err := Start(p, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetFeature("phone", true); err != errNoPhone {
		t.Error(err)
	}
	a.Stop()
	f := &fakePhone{}
	o.Phone = f
	if a, err = Start(p, o); err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	if f.opened != 0 || f.closed != 1 {
		t.Error("before it is on:", *f)
	}
	if err := a.SetFeature("phone", true); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := a.State(); s.Phone == phone.ErrNotAllowed.Error() {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the missing permission was not reported")
		}
	}
	if err := a.SetFeature("phone", false); err != nil {
		t.Fatal(err)
	}
	if s, _ := a.State(); f.closed != 2 || s.Phone != "" {
		t.Error("after it is off:", *f, s.Phone)
	}
}
