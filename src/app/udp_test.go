package app

import (
	"bytes"
	"net"
	"strings"
	"testing"
	"time"
)

func TestUDPTunnel(t *testing.T) {
	a, b := linked(t)
	// A server that sends everything back.
	server, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	ok(t, err)
	defer server.Close()
	go func() {
		p := make([]byte, 65535)
		for {
			n, who, err := server.ReadFromUDP(p)
			if err != nil {
				return
			}
			server.WriteToUDP(p[:n], who)
		}
	}()
	free, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	ok(t, err)
	here := free.LocalAddr().String()
	free.Close()
	target := "udp:" + server.LocalAddr().String()
	b.call(Request{Do: "tunnel.allow", Target: target, ID: a.id()})
	a.call(Request{Do: "tunnel.add", Listen: here, ID: b.id(), Target: target})
	if l := a.state().Tunnels; len(l) != 1 || l[0].Listen != "udp:"+here {
		t.Fatal(l)
	}
	program := func() net.Conn {
		c, err := net.Dial("udp", here)
		ok(t, err)
		t.Cleanup(func() { c.Close() })
		return c
	}
	echo := func(c net.Conn, s []byte) bool {
		c.Write(s)
		c.SetReadDeadline(time.Now().Add(time.Second))
		p := make([]byte, 65535)
		n, err := c.Read(p)
		return err == nil && bytes.Equal(p[:n], s)
	}
	// Two programs at once get their own answers, also large ones.
	one, two := program(), program()
	if !echo(one, []byte("one")) || !echo(two, bytes.Repeat([]byte("x"), 60000)) || !echo(one, []byte("again")) {
		t.Error("no answer")
	}
	if p := a.state().Tunnels[0].Problem; p != "" {
		t.Error(p)
	}
	// Without leave there is none, also where there was before.
	b.call(Request{Do: "tunnel.deny", Target: target})
	until(t, "closed", func() bool { return !echo(one, []byte("late")) })
	until(t, "told", func() bool {
		echo(one, []byte("late"))
		return strings.Contains(a.state().Tunnels[0].Problem, "not allowed")
	})
	a.call(Request{Do: "tunnel.remove", Listen: "udp:" + here})
	until(t, "free again", func() bool {
		c, err := net.ListenPacket("udp", here)
		if err != nil {
			return false
		}
		c.Close()
		return true
	})
}
