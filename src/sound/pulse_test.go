//go:build linux && !android

package sound

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/jfreymuth/pulse/proto"
)

// server starts a sound server that plays into nothing.
func server(t *testing.T) (kill func()) {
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
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	for i := 0; !Possible(); i++ {
		if i > 100 {
			t.Fatal("no server")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return func() { c.Process.Kill() }
}

// The server can stop at any time, also just when the sound ends.
func TestServerStops(t *testing.T) {
	for range 5 {
		kill := server(t)
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() { Play(ctx, func(b []float32) { clear(b) }) })
			wg.Go(func() { Record(ctx, func([]float32) {}) })
		}
		time.Sleep(300 * time.Millisecond)
		go kill()
		cancel()
		wg.Wait()
	}
}

func TestPulse(t *testing.T) {
	server(t)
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

// What plays is recorded, but no longer goes to the loudspeaker, until the end.
func TestQuiet(t *testing.T) {
	server(t)
	c, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	sinks := func() (now string, playing map[string]int, all int) {
		var s proto.GetServerInfoReply
		var l proto.GetSinkInfoListReply
		var in proto.GetSinkInputInfoListReply
		for _, err := range []error{c.RawRequest(&proto.GetServerInfo{}, &s), c.RawRequest(&proto.GetSinkInfoList{}, &l), c.RawRequest(&proto.GetSinkInputInfoList{}, &in)} {
			if err != nil {
				t.Fatal(err)
			}
		}
		playing = map[string]int{}
		for _, i := range in {
			for _, x := range l {
				if x.SinkIndex == i.SinkIndex {
					playing[strings.TrimRight(x.SinkName, "0123456789")]++
				}
			}
		}
		return strings.TrimRight(s.DefaultSinkName, "0123456789"), playing, len(l)
	}
	// One that was left by a program that is gone.
	if err := c.RawRequest(&proto.LoadModule{Name: "module-null-sink", Args: "sink_name=" + nowhere + "999999999"}, &proto.LoadModuleReply{}); err != nil {
		t.Fatal(err)
	}
	Tidy()
	if now, _, n := sinks(); now != "none" || n != 1 {
		t.Fatal("not tidied", now, n)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go Play(ctx, func(b []float32) { clear(b) }) // from another device; it stays
	other, err := pulse.NewClient(pulse.ClientApplicationName("Music"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	n := 0
	s, err := other.NewPlayback(pulse.Float32Reader(func(b []float32) (int, error) {
		n += copy(b, tone(n, len(b)/Channels)) / Channels
		return len(b), nil
	}), pulse.PlaybackStereo, pulse.PlaybackSampleRate(Rate), pulse.PlaybackLatency(0.05))
	if err != nil {
		t.Fatal(err)
	}
	s.Start()
	time.Sleep(200 * time.Millisecond)
	if _, p, _ := sinks(); p["none"] != 2 {
		t.Fatal(p)
	}
	for range 2 { // it can be done again
		var wg sync.WaitGroup
		var mu sync.Mutex
		var got []float32
		first, stop := context.WithTimeout(ctx, 1200*time.Millisecond)
		second, stop2 := context.WithTimeout(ctx, 3500*time.Millisecond)
		wg.Go(func() { RecordQuiet(first, func([]float32) {}) })
		wg.Go(func() {
			if err := RecordQuiet(second, func(b []float32) { mu.Lock(); got = append(got, b...); mu.Unlock() }); err != context.DeadlineExceeded {
				t.Error(err)
			}
		})
		time.Sleep(1800 * time.Millisecond) // the first one is over
		if now, p, n := sinks(); now != nowhere || p[nowhere] != 1 || p["none"] != 1 || n != 2 {
			t.Error(now, p, n)
		}
		wg.Wait()
		stop()
		stop2()
		if now, p, n := sinks(); now != "none" || p["none"] != 2 || n != 1 {
			t.Error("not as before", now, p, n)
		}
		if len(got) < Rate*Channels {
			t.Fatal("recorded only", len(got))
		}
		if l := loudness(got[len(got)-Rate/2*Channels:], 440); math.Abs(l-0.3) > 0.02 {
			t.Error("loudness", l)
		}
	}
}
