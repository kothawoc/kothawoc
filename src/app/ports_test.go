package app

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"personalsync/profile"
)

func TestPorts(t *testing.T) {
	taken := func() (net.Listener, int) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		ok(t, err)
		t.Cleanup(func() { ln.Close() })
		return ln, ln.Addr().(*net.TCPAddr).Port
	}
	free := func() int {
		ln, p := taken()
		ln.Close()
		return p
	}
	p, err := profile.Open(t.TempDir())
	ok(t, err)
	_, used := taken()
	_, usedTLS := taken()
	good := free()

	// Ports that something else has do not keep it from starting, with and without TLS.
	ok(t, SavePort(p, "dav", Port{Port: used}))
	ok(t, SavePort(p, "ldap", Port{Port: good, TLS: usedTLS}))
	at := func(n int) string { return "127.0.0.1:" + strconv.Itoa(n) }
	o := Options{TLS: true, DAV: at(free()), LDAP: at(free())}
	x, err := Start(p, o)
	ok(t, err)
	a := &dev{t: t, App: x}
	find := func(name string) (s Service) {
		for _, s = range a.state().Services {
			if s.Name == name {
				return s
			}
		}
		return Service{}
	}
	if s := find("dav"); s.Problem == "" || s.Addr != at(used) {
		t.Errorf("%+v", s)
	}
	if s := find("ldap"); s.Problem != "" || s.TLSProblem == "" || s.TLS != "" || s.Addr != at(good) {
		t.Errorf("%+v", s)
	}
	// Then others can be chosen, at once.
	one, two := free(), free()
	a.call(Request{Do: "port", Name: "dav", Port: Port{Port: one, TLS: two}})
	s := find("dav")
	if s.Problem+s.TLSProblem != "" || s.Addr != at(one) || s.TLS != at(two) || a.state().Ports["dav"] != (Port{one, two}) {
		t.Errorf("%+v", s)
	}
	for _, addr := range []string{s.Addr, s.TLS} {
		c, err := net.Dial("tcp", addr)
		ok(t, err)
		c.Close()
	}
	// One that is taken is refused, and it stays where it is.
	if err := a.SetPort("dav", Port{Port: used}); err == nil || find("dav") != s {
		t.Error(err, find("dav"))
	}
	a.call(Request{Do: "port", Name: "dav", Port: Port{Port: two, TLS: one}}) // its own are not taken
	for _, bad := range []struct {
		name string
		p    Port
	}{{"tor", Port{Port: 7000}}, {"dav", Port{Port: 70000}}, {"dav", Port{TLS: -1}}, {"dav", Port{Port: 7000, TLS: 7000}}} {
		if a.SetPort(bad.name, bad.p) == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	// Also for one that is off.
	ok(t, a.SetFeature("dav", false))
	three := free()
	ok(t, a.SetPort("dav", Port{Port: three, TLS: one}))
	if find("dav") != (Service{}) {
		t.Error("switched on")
	}
	ok(t, a.Stop())
	saved, err := SavedPorts(p)
	ok(t, err)
	if saved["dav"] != (Port{three, one}) || saved["imap"] != (Port{5143, 15143}) {
		t.Error(saved)
	}

	// The command line goes first, and then it must work.
	o.DAV, o.Must = at(used), map[string]bool{"dav": true}
	if x, err := Start(p, o); err == nil {
		x.Stop()
		t.Error("started without what it must have")
	} else if !strings.Contains(err.Error(), "dav") {
		t.Error(err)
	}
	ok(t, SavePort(p, "dav", Port{}))
	ok(t, SavePort(p, "ldap", Port{}))
	if b, err := os.ReadFile(filepath.Join(p.Dir, portsFile)); err != nil || strings.Contains(string(b), "dav") {
		t.Error(string(b), err)
	}
	if (Port{Port: 60000}).secure() != 50000 {
		t.Error("no such port")
	}
}
