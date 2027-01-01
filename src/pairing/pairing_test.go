package pairing

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"personalsync/identity"
)

func TestCode(t *testing.T) {
	c := New(identity.ID{1, 2, 3}, []netip.AddrPort{netip.MustParseAddrPort("192.168.1.5:40000"), netip.MustParseAddrPort("[fd00::1]:40000")})
	s := c.String()
	if strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789:") != "" {
		t.Errorf("%s has characters that take more room", s)
	}
	got, err := Parse(" " + strings.ToLower(s[:40]) + "\n" + s[40:] + " ")
	if err != nil || got.ID != c.ID || got.Secret != c.Secret || len(got.Addrs) != 2 || got.Addrs[1] != c.Addrs[1] {
		t.Errorf("%+v %v", got, err)
	}
	if old, err := Parse("PersonalSync:1:" + s[len(prefix):]); err != nil || old.ID != c.ID {
		t.Error("a code from before the new name:", err)
	}
	for _, bad := range []string{"", "x", "KOTHAWOC:1:", "KOTHAWOC:2:" + s[len(prefix):], s[:80], strings.Replace(s, s[20:22], "77", 1), "https://example.org"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

type end struct {
	Side
	trusted bool
	asked   bool
}

func run(t *testing.T, a, b *end) (error, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	x, y := net.Pipe()
	errs := make(chan error, 1)
	go func() { _, err := a.Show(ctx, x); x.Close(); errs <- err }()
	_, err := b.Read(ctx, y)
	y.Close()
	return <-errs, err
}

func ends(others int, answers ...bool) (*end, *end) {
	a, b := &end{}, &end{}
	a.Self, a.Peer = identity.ID{1}, identity.ID{2}
	b.Self, b.Peer = a.Peer, a.Self
	for i, e := range []*end{a, b} {
		e.Me = Info{Name: "n", Others: others}
		e.Trust = func(Info) error { e.trusted = true; return nil }
		e.Merge = func(ctx context.Context, _ Info) bool {
			e.asked = true
			if i >= len(answers) { // never answers
				<-ctx.Done()
				return false
			}
			return answers[i]
		}
	}
	return a, b
}

func TestPair(t *testing.T) {
	a, b := ends(0)
	b.Me.Others = 3
	if e1, e2 := run(t, a, b); e1 != nil || e2 != nil || !a.trusted || !b.trusted || a.asked || b.asked {
		t.Error(e1, e2, a, b)
	}
	a, b = ends(1, true, true)
	if e1, e2 := run(t, a, b); e1 != nil || e2 != nil || !a.trusted || !b.trusted || !a.asked || !b.asked {
		t.Error("merge", e1, e2)
	}
	for _, answers := range [][]bool{{true, false}, {false, true}, {false, false}, {false}} {
		a, b = ends(1, answers...)
		if e1, e2 := run(t, a, b); !errors.Is(e1, ErrDeclined) || !errors.Is(e2, ErrDeclined) || a.trusted || b.trusted {
			t.Error("declined", answers, e1, e2, a.trusted, b.trusted)
		}
	}
	a, b = ends(0)
	b.Secret[0]++
	if e1, e2 := run(t, a, b); !errors.Is(e1, ErrWrongCode) || e2 == nil || a.trusted || b.trusted {
		t.Error("wrong secret", e1, e2)
	}
	a, b = ends(0)
	a.Trust = func(Info) error { return errors.New("disk full") }
	if e1, e2 := run(t, a, b); e1 == nil || e2 == nil || b.trusted {
		t.Error("one of them could not save", e1, e2)
	}
}
