package app

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestCommands(t *testing.T) {
	a, b := linked(t) // b runs them
	done := make(chan string, 9)
	p := b.Profile
	ok(t, b.Stop())
	b.run = func(line string) error { done <- line; return nil }
	b.start(p)
	until(t, "gone", func() bool { return len(a.node.Links()) == 0 })
	relink(a, b)
	there := func() string { return strings.Join(a.state().Devices[0].Commands, ",") }
	ok(t, b.setCommand("Lock", "lock it"))
	if a.runThere(b.id(), "Lock") == nil || there() != "" {
		t.Error("without leave")
	}
	ok(t, b.allowCommands(a.id(), true))
	until(t, "one", func() bool { return there() == "Lock" })
	ok(t, b.setCommand("Off", "off"))
	ok(t, b.setCommand("Lock", "lock"))
	until(t, "two", func() bool { return there() == "Lock,Off" })
	ok(t, a.runThere(b.id(), "Lock"))
	if s := <-done; s != "lock" {
		t.Error(s)
	}
	for _, err := range []error{a.runThere(b.id(), "lock"), a.runThere(b.id(), ""), a.setCommand("x", "x"), b.setCommand("Out", ""), b.setCommand(" ", "x"), a.allowCommands(b.id(), true)} {
		if err == nil {
			t.Error("accepted")
		}
	}
	ok(t, b.setCommand("Lock", ""))
	until(t, "one left", func() bool { return there() == "Off" })
	ok(t, b.allowCommands(a.id(), false))
	until(t, "taken back", func() bool { return there() == "" })
	if len(done) > 0 {
		t.Error("ran more")
	}
}

func TestRunCommand(t *testing.T) {
	f := t.TempDir() + "/x"
	ok(t, RunCommand("echo $((1+1)) >"+f))
	if b, _ := os.ReadFile(f); string(b) != "2\n" {
		t.Errorf("%q", b)
	}
	if err := RunCommand("echo no way >&2; exit 3"); err == nil || err.Error() != "the command failed: no way" {
		t.Error(err)
	}
	if err := RunCommand("exit 3"); err == nil || !strings.Contains(err.Error(), "status 3") {
		t.Error(err)
	}
	from := time.Now()
	ok(t, RunCommand("sleep 5 &")) // does not wait for it
	if time.Since(from) > 2*time.Second {
		t.Error("waited")
	}
}
