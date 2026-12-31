package store

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

// Set BIG=100000 to measure a folder with that many files.
func TestBig(t *testing.T) {
	var n int
	if fmt.Sscan(os.Getenv("BIG"), &n); n == 0 {
		t.Skip("only for measuring")
	}
	d := newDev(t, 1)
	begin := time.Now()
	lap := func(what string) {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		t.Logf("%-14s %8v  %d MB in use", what, time.Since(begin).Round(time.Millisecond), m.HeapInuse>>20)
		begin = time.Now()
	}
	for i := range n {
		p := d.file(fmt.Sprintf("mail/%02x/%d", i%256, i))
		if i < 256 {
			os.MkdirAll(p[:len(p)-len(fmt.Sprint(i))], 0o700)
		}
		if err := os.WriteFile(p, fmt.Append(nil, i), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lap("written")
	d.scan()
	lap("first scan")
	d.scan()
	lap("second scan")
	d.List("mail")
	lap("list")
	d.Since(Cursor{})
	lap("changes")
	d.Close()
	lap("close")
	d.open(1)
	lap("open")
	d.scan()
	lap("scan")
}
