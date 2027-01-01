//go:build linux

package profile

import (
	"syscall"
	"testing"

	"personalsync/identity"
)

// A disk that is full while a device is added must not make the others unknown.
func TestTrustOnFullDisk(t *testing.T) {
	p, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]identity.ID, 2)
	for i := range ids {
		q, err := Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = q.ID
	}
	if err := p.Trust(Peer{ID: ids[0], Name: "first"}); err != nil {
		t.Fatal(err)
	}
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Skip(err)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 120, Max: old.Max}); err != nil {
		t.Skip(err)
	}
	err = p.Trust(Peer{ID: ids[1], Name: "second"})
	if e := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); e != nil {
		t.Fatal(e)
	}
	if err == nil {
		t.Error("no error")
	}
	if !p.Trusted(ids[0]) || p.Trusted(ids[1]) {
		_, err := p.Peers()
		t.Error("the first is no longer trusted:", err)
	}
}
