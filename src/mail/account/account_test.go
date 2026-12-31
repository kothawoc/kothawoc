package account

import (
	"slices"
	"testing"

	"personalsync/disk"
)

func good() Account {
	return Account{Name: "work", User: "ann", Password: "x", Protocol: "imap", Server: "mail.example.org:993", Security: "tls",
		Folders: []Folder{{"INBOX", "Inbox"}}, Send: Send{Server: "mail.example.org:465", Security: "tls"}, Addresses: []string{"ann@example.org"}}
}

func TestCheck(t *testing.T) {
	if err := good().Check(); err != nil {
		t.Fatal(err)
	}
	for i, bad := range []func(*Account){
		func(a *Account) { a.Security = "none" },
		func(a *Account) { a.Security, a.Server = "none", "localhost.example.org:143" },
		func(a *Account) { a.Send.Security = "none" },
		func(a *Account) { a.Send.Security = "" },
		func(a *Account) { a.Security = "" },
		func(a *Account) { a.Name = "../x" },
		func(a *Account) { a.User = "a\r\nb" },
		func(a *Account) { a.Folders = []Folder{{"INBOX", "a//b"}} },
		func(a *Account) { a.Addresses = nil },
		func(a *Account) { a.Addresses = []string{"ann"} },
		func(a *Account) { a.Protocol, a.Send = "", Send{} },
	} {
		a := good()
		bad(&a)
		if a.Check() == nil {
			t.Errorf("%d accepted: %+v", i, a)
		}
	}
}

func TestSaveAndLoad(t *testing.T) {
	d, err := disk.Plain(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.MkdirAll(".sync")
	if err := Save(d, good(), "secret"); err != nil {
		t.Fatal(err)
	}
	l, err := Load(d)
	if err != nil || len(l) != 1 || l[0].Password != "secret" || l[0].Send.Server != good().Send.Server {
		t.Fatalf("%+v %v", l, err)
	}
	if err := Remove(d, "work"); err != nil {
		t.Fatal(err)
	}
	if l, err := Load(d); err != nil || len(l) != 0 {
		t.Fatal(l, err)
	}
}

func TestChoose(t *testing.T) {
	acc := func(name string, addresses ...string) Account {
		return Account{Name: name, Send: Send{Server: "x:1"}, Addresses: addresses}
	}
	list := []Account{
		acc("home", "ann@example.com", "a.smith@gmail.com"),
		acc("work", "ann@work.example", "ann-smith@work.example"),
		acc("own", "*@ann.example"),
		acc("own-shop", "shop@ann.example"),
		acc("twin", "ann@twin.example"),
		acc("twin2", "ann@twin.example"),
		{Name: "fetch-only", Addresses: []string{"bob@example.com"}},
	}
	for _, c := range []struct {
		from, want string
		likely     []string
	}{
		{"ann@example.com", "home", nil},
		{"Ann@EXAMPLE.com", "home", nil},
		{"ann+shop@example.com", "home", nil},
		{"ann-shop@example.com", "home", nil},
		{"ann_shop@example.com", "home", nil},
		{"asmith+x@googlemail.com", "home", nil},
		{"ann-smith-x@work.example", "work", nil},
		{"anything@ann.example", "own", nil},
		{"shop+1@ann.example", "own-shop", nil},
		{"ann@twin.example", "", []string{"twin", "twin2"}},
		{"anna@example.com", "", []string{"home"}}, // someone else, perhaps
		{"info@work.example", "", []string{"work"}},
		{"bob@example.com", "", []string{"home"}},
		{"ann@sub.example.com", "", nil},
		{"ann@elsewhere.example", "", nil},
		{"me@personalsync", "", nil},
		{"", "", nil},
	} {
		a, ok, likely := Choose(list, c.from)
		if a.Name != c.want || ok != (c.want != "") || !slices.Equal(likely, c.likely) {
			t.Errorf("%q: got %q %v %q", c.from, a.Name, ok, likely)
		}
	}
}

func TestEndpoint(t *testing.T) {
	for _, c := range [][4]string{
		{"mail.example.org", "", "mail.example.org:993", "tls"},
		{"mail.example.org", "starttls", "mail.example.org:143", "starttls"},
		{"mail.example.org:143", "", "mail.example.org:143", "starttls"},
		{" 127.0.0.1:1143 ", "none", "127.0.0.1:1143", "none"},
		{"[::1]", "", "[::1]:993", "tls"},
	} {
		if s, sec := Endpoint(c[0], c[1], "993", "143"); s != c[2] || sec != c[3] {
			t.Error(c, s, sec)
		}
	}
}
