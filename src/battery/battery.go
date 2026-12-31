// Package battery tells how full the battery of a Linux computer is.
package battery

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Read returns the level in percent, and whether the computer runs from the
// mains. It returns false if there is no battery. That of a mouse does not count.
func Read() (percent int, charging, ok bool) { return read("/sys/class/power_supply") }

func read(dir string) (percent int, charging, ok bool) {
	l, _ := filepath.Glob(filepath.Join(dir, "*"))
	var sum, n int
	discharging := false
	for _, d := range l {
		get := func(name string) string {
			b, _ := os.ReadFile(filepath.Join(d, name))
			return strings.TrimSpace(string(b))
		}
		if get("type") != "Battery" || get("scope") == "Device" {
			continue
		}
		v, err := strconv.Atoi(get("capacity"))
		if err != nil {
			continue
		}
		sum, n = sum+min(100, max(0, v)), n+1
		discharging = discharging || get("status") == "Discharging"
	}
	if n == 0 {
		return 0, false, false
	}
	return sum / n, !discharging, true
}
