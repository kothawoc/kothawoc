package tunnel

import "testing"

func TestTarget(t *testing.T) {
	for in, want := range map[string]string{
		"8080": "127.0.0.1:8080", " localhost:22 ": "127.0.0.1:22", ":80": "127.0.0.1:80", "Printer.LAN:631": "printer.lan:631",
		"[::1]:5": "[::1]:5", "UDP:53": "udp:127.0.0.1:53", "udp:dns.lan:53": "udp:dns.lan:53", "udp:udp:53": "", "udp:": "", "[0:0::1]:05": "[::1]:5", "192.168.1.5:80": "192.168.1.5:80",
		"": "", "0": "", "65536": "", "x": "", "a b:80": "", "::1:80": "", "a\n:80": "", "http://x:80": "", "a/b:80": "",
	} {
		got, err := Target(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}
