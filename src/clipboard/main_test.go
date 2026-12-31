package clipboard

import (
	"os"
	"testing"
)

// The clipboard of the desktop where the tests run is never touched.
func TestMain(m *testing.M) {
	for _, v := range []string{"WAYLAND_DISPLAY", "WAYLAND_SOCKET", "DISPLAY"} {
		os.Unsetenv(v)
	}
	os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	os.Setenv("XDG_RUNTIME_DIR", "/nonexistent")
	os.Exit(m.Run())
}
