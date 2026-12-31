package battery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	put := func(name string, files map[string]string) {
		os.Mkdir(filepath.Join(dir, name), 0o700)
		for f, s := range files {
			os.WriteFile(filepath.Join(dir, name, f), []byte(s+"\n"), 0o600)
		}
	}
	put("AC", map[string]string{"type": "Mains"})
	put("mouse", map[string]string{"type": "Battery", "scope": "Device", "capacity": "3", "status": "Discharging"})
	if _, _, ok := read(dir); ok {
		t.Error("found one")
	}
	put("BAT0", map[string]string{"type": "Battery", "capacity": "80", "status": "Discharging"})
	put("BAT1", map[string]string{"type": "Battery", "capacity": "40", "status": "Not charging"})
	if p, c, ok := read(dir); p != 60 || c || !ok {
		t.Error(p, c, ok)
	}
	put("BAT0", map[string]string{"status": "Full"})
	if _, c, _ := read(dir); !c {
		t.Error("not charging")
	}
}
