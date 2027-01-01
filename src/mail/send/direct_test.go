package send

import (
	"slices"
	"sync"
	"testing"
	"time"

	"personalsync/disk"
	"personalsync/mail/account"
)

func TestDirect(t *testing.T) {
	patience = 1500 * time.Millisecond
	t.Cleanup(func() { patience = 10 * time.Minute })
	server, client := certificate(t)
	p := newProvider(t, "tls", server)
	d := newDevice(t, 1, client)
	d.stop()
	var mu sync.Mutex
	rules := map[string]string{"ben": Direct, "carl": Only, "dora": Never}
	d.Friend = func(address string) (ToFriend, bool) {
		who := address[:len(address)-len("@x.example")]
		r := d.Rule(who)
		return ToFriend{who, r == Only}, r == Direct || r == Only
	}
	d.Rule = func(who string) string { mu.Lock(); defer mu.Unlock(); return rules[who] }
	d.start()
	d.account("a", p, "tls", nil, "me@x.example")
	left := func(n int) { t.Helper(); until(t, "outbox", func() bool { return len(d.outbox()) == n }) }
	ways := func() (out []bool) {
		for _, w := range Reports(d.Device.Files)[0].Ways {
			out = append(out, w.Direct)
		}
		return out
	}

	// Each by their way. The provider only hears of those who are no friends.
	ok(t, d.submit("me@x.example", "one", "ben@x.example", "eve@x.example", "carl@x.example", "dora@x.example"))
	p.wait(t, "dora@x.example: one", "eve@x.example: one")
	until(t, "the provider's answer", func() bool { return len(d.one().Status.To) == 2 })
	e := d.one()
	if l := e.Pending(d.Rule); !slices.Equal(l, []string{"ben", "carl"}) || len(e.Status.To) != 2 {
		t.Fatal(l, e.Status)
	}
	ok(t, Got(d.Device.Files, e.Item, "ben"))
	ok(t, Got(d.Device.Files, e.Item, "ben")) // by another device too
	time.Sleep(2 * time.Second)
	if e := d.one(); !slices.Equal(e.Pending(d.Rule), []string{"carl"}) {
		t.Error("carl does not wait")
	}
	ok(t, Got(d.Device.Files, e.Item, "carl"))
	left(0)
	if w := ways(); !slices.Equal(w, []bool{true, false, true, false}) {
		t.Error(w)
	}
	if l := p.list(); len(l) != 2 {
		t.Error("the provider got more", l)
	}
	until(t, "no files are left", func() bool { return len(d.Device.Files.List(Outbox)) == 0 }) // one after the other

	// Nobody comes, so the provider gets it, with Bcc and To as written.
	began := time.Now()
	ok(t, d.submit("me@x.example", "two", "ben@x.example"))
	left(0)
	if time.Since(began) < time.Second || len(p.list()) != 3 || ways()[0] {
		t.Error("not after waiting", p.list())
	}
	// Refused: at once.
	began = time.Now()
	ok(t, d.submit("me@x.example", "three", "ben@x.example"))
	ok(t, Refused(d.Device.Files, d.one().Item, "ben"))
	left(0)
	if time.Since(began) > patience {
		t.Error("it waited")
	}
	// Only directly, and refused: the user decides.
	ok(t, d.submit("me@x.example", "four", "carl@x.example"))
	e = d.one()
	ok(t, Refused(d.Device.Files, e.Item, "carl"))
	until(t, "told", func() bool { return len(d.inbox()) == 1 })
	list := account.All(d.Device.Files, func(string, error) {})
	if x := d.one().Plan(list, d.Rule); x.Ask == "" || len(x.Likely) != 1 {
		t.Error(x)
	}
	if n := len(p.list()); n != 4 {
		t.Error("the provider got what it must not get", p.list())
	}
	d.outside(func(fs disk.FS) error { return Choose(fs, e, list[0]) })
	left(0)
	p.wait(t, "ben@x.example: three", "ben@x.example: two", "carl@x.example: four", "dora@x.example: one", "eve@x.example: one")

	// The one for whom it was meant is no friend any more: what may only go
	// directly stays.
	ok(t, d.submit("me@x.example", "five", "carl@x.example"))
	mu.Lock()
	delete(rules, "carl")
	mu.Unlock()
	time.Sleep(500 * time.Millisecond)
	if d.one(); len(p.list()) != 5 {
		t.Error("the provider got it", p.list())
	}
	// Without an account mail to friends still goes.
	ok(t, d.submit("me@other.example", "six", "ben@x.example"))
	time.Sleep(300 * time.Millisecond)
	for _, e := range d.outbox() {
		if e.Subject == "six" {
			if x := e.Plan(list, d.Rule); x.Ask != "" || len(x.Waits) != 1 {
				t.Errorf("%+v", x)
			}
			ok(t, Got(d.Device.Files, e.Item, "ben"))
		}
	}
	left(1)
}
