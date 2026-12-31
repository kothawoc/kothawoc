//go:build linux && !android

package sound

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// It uses a sound server of its own that plays into nothing.
func TestPulse(t *testing.T) {
	if _, err := exec.LookPath("pulseaudio"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	t.Setenv("PULSE_SERVER", "unix:"+filepath.Join(dir, "s"))
	t.Setenv("PULSE_COOKIE", filepath.Join(dir, "cookie"))
	if Possible() {
		t.Fatal("found another server")
	}
	c := exec.Command("pulseaudio", "-n", "--daemonize=no", "--use-pid-file=no", "--exit-idle-time=-1", "--realtime=no", "--high-priority=no",
		"-L", "module-null-sink sink_name=none rate=48000", "-L", "module-native-protocol-unix auth-anonymous=1 socket="+filepath.Join(dir, "s"))
	c.Env = []string{"HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "PATH=" + os.Getenv("PATH"), "DBUS_SESSION_BUS_ADDRESS=none"}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Wait()
	defer c.Process.Kill()
	for i := 0; !Possible(); i++ {
		if i > 100 {
			t.Fatal("no server")
		}
		time.Sleep(50 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3500*time.Millisecond) // it begins with a block of 2 seconds
	defer cancel()
	played := make(chan error, 1)
	go func() {
		n := 0
		played <- Play(ctx, func(b []float32) { n += copy(b, tone(n, len(b)/Channels)) / Channels })
	}()
	var got []float32
	if err := Record(ctx, func(b []float32) { got = append(got, b...) }); err != context.DeadlineExceeded {
		t.Error(err)
	}
	if err := <-played; err != context.DeadlineExceeded {
		t.Error(err)
	}
	if len(got) < Rate*Channels {
		t.Fatal("recorded only", len(got))
	}
	if l := loudness(got[len(got)-Rate/2*Channels:], 440); math.Abs(l-0.3) > 0.02 {
		t.Error("loudness", l)
	}
}
