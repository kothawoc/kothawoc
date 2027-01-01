package clipboard

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// It runs a compositor of its own that shows nothing.
func TestWayland(t *testing.T) {
	for _, p := range []string{"kwin_wayland", "wl-copy", "wl-paste"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(err)
		}
	}
	dir := t.TempDir()
	env := []string{"HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "PATH=" + os.Getenv("PATH"), "DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent", "LANG=C.UTF-8", "KWIN_COMPOSE=Q", "WAYLAND_DISPLAY=w"}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("WAYLAND_DISPLAY", "w")
	if err := Set("x"); err != ErrNone {
		t.Fatal(err)
	}
	c := exec.Command("kwin_wayland", "--virtual", "--no-lockscreen", "--no-global-shortcuts", "--socket", "w")
	c.Env = env[:len(env)-1]
	if err := c.Start(); err != nil {
		t.Skip(err)
	}
	defer c.Wait()
	defer c.Process.Kill()
	end := time.Now().Add(20 * time.Second)
	for _, err := os.Stat(filepath.Join(dir, "w")); err != nil; _, err = os.Stat(filepath.Join(dir, "w")) {
		if time.Now().After(end) {
			t.Skip("the compositor does not start here")
		}
		time.Sleep(50 * time.Millisecond)
	}
	env = append(env[:len(env)-1], "WAYLAND_DISPLAY=w")
	try(t, env)
}

// It is run by hand in a container with GNOME, see docs/limits.md.
func TestGNOME(t *testing.T) {
	if os.Getenv("CLIPBOARD_TEST_GNOME") == "" {
		t.Skip("only in a container with GNOME")
	}
	for _, v := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR"} {
		t.Setenv(v, before[v])
	}
	if _, err := openWayland(nil); err != ErrNone {
		t.Fatal("this is another way:", err)
	}
	try(t, os.Environ())
}

// try uses the clipboard of the desktop that env tells of.
func try(t *testing.T, env []string) {
	tool := func(name, in string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		x := exec.CommandContext(ctx, name, args...)
		x.Env, x.Stdin = env, strings.NewReader(in)
		var out strings.Builder
		if name == "wl-paste" { // wl-copy stays behind and would keep it open
			x.Stdout = &out
		}
		if err := x.Run(); err != nil {
			t.Fatal(name, err)
		}
		return out.String()
	}
	tool("wl-copy", "before")
	time.Sleep(200 * time.Millisecond)

	changed := make(chan bool, 9)
	ctx, cancel := context.WithCancel(t.Context())
	over := make(chan bool)
	go func() { Watch(ctx, func() { changed <- true }); close(over) }()
	wait := func(want string) {
		t.Helper()
		select {
		case <-changed:
		case <-time.After(5 * time.Second):
			t.Fatal("no news")
		}
		if s, err := Get(); err != nil || s != want {
			t.Fatalf("%q %v", s, err)
		}
	}
	time.Sleep(500 * time.Millisecond)
	if s, err := Get(); err != nil || s != "before" || len(changed) > 0 {
		t.Fatal(s, err, len(changed))
	}
	long := strings.Repeat("Tää 😀 ", 50000)
	tool("wl-copy", long)
	wait(long)
	if err := Set("mine é"); err != nil {
		t.Fatal(err)
	}
	wait("mine é")
	if s := tool("wl-paste", "", "-n"); s != "mine é" {
		t.Errorf("%q", s)
	}
	if err := Set(long); err != nil {
		t.Fatal(err)
	}
	wait(long)
	if s := tool("wl-paste", "", "-n"); s != long {
		t.Error("the long text arrived with", len(s))
	}
	tool("wl-copy", "picture", "-t", "image/png")
	wait("")
	if _, err := GetPicture(); err == nil {
		t.Error("that was no picture")
	}
	var file bytes.Buffer
	pic := image.NewGray(image.Rect(0, 0, 900, 700))
	for i := range pic.Pix {
		pic.Pix[i] = byte(i * i >> 3)
	}
	if err := png.Encode(&file, pic); err != nil {
		t.Fatal(err)
	}
	tool("wl-copy", file.String(), "-t", "image/png")
	wait("")
	if b, err := GetPicture(); err != nil || !bytes.Equal(b, file.Bytes()) {
		t.Error("picture", len(b), err)
	}
	tool("wl-copy", "text")
	wait("text")
	if b, err := GetPicture(); err != nil || b != nil {
		t.Error("text as a picture", len(b), err)
	}
	if err := SetPicture(file.Bytes()); err != nil {
		t.Fatal(err)
	}
	wait("")
	if s := tool("wl-paste", "", "-t", "image/png"); s != file.String() {
		t.Error("the picture arrived with", len(s), "of", file.Len())
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, pic, nil); err != nil {
		t.Fatal(err)
	}
	tool("wl-copy", jpg.String(), "-t", "image/jpeg")
	wait("")
	if b, err := GetPicture(); err != nil || CheckPicture(b) != nil {
		t.Error("jpeg", err)
	}
	tool("wl-copy", "secret", "-t", secretMime)
	wait("")
	cancel()
	select {
	case <-over:
	case <-time.After(5 * time.Second):
		t.Error("does not stop")
	}
}
