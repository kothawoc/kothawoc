package clipboard

import (
	"os"
	"testing"
)

var before = map[string]string{} // what the environment was

// The clipboard of the desktop where the tests run is never touched.
func TestMain(m *testing.M) {
	for _, v := range []string{"WAYLAND_DISPLAY", "WAYLAND_SOCKET", "DISPLAY"} {
		before[v] = os.Getenv(v)
		os.Unsetenv(v)
	}
	os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	before["XDG_RUNTIME_DIR"] = os.Getenv("XDG_RUNTIME_DIR")
	os.Setenv("XDG_RUNTIME_DIR", "/nonexistent")
	os.Exit(m.Run())
}
