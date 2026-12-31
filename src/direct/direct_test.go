package direct

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/pion/turn/v5"
	"github.com/pion/webrtc/v4"
)

func TestPick(t *testing.T) {
	for _, x := range strings.Fields(stunList) {
		if _, _, err := net.SplitHostPort(x); err != nil {
			t.Error(err)
		}
	}
	all := map[string]bool{}
	for range 50 {
		l := pick(asked)
		if len(l) != asked || owner(l[0]) == owner(l[1]) || owner(l[1]) == owner(l[2]) || owner(l[0]) == owner(l[2]) {
			t.Fatal(l)
		}
		for _, x := range l {
			all[x] = true
		}
	}
	if len(all) < 50 {
		t.Error("always the same ones:", len(all))
	}
}

type result struct {
	pc  *webrtc.PeerConnection
	err error
}

// pair connects two, and sends a word from one to the other.
func pair(t *testing.T, a, b Settings) (string, error) {
	t.Helper()
	x, y := net.Pipe()
	heard := make(chan string, 1)
	other := make(chan result, 1)
	go func() {
		pc, err := Connect(t.Context(), y, false, b, func(pc *webrtc.PeerConnection) error {
			pc.OnDataChannel(func(d *webrtc.DataChannel) {
				d.OnMessage(func(m webrtc.DataChannelMessage) { heard <- string(m.Data) })
			})
			return nil
		})
		other <- result{pc, err}
	}()
	pc, err := Connect(t.Context(), x, true, a, func(pc *webrtc.PeerConnection) error {
		d, err := pc.CreateDataChannel("x", nil)
		if err == nil {
			d.OnOpen(func() { d.SendText("hello") })
		}
		return err
	})
	r := <-other
	if r.pc != nil {
		defer r.pc.Close()
	}
	if pc != nil {
		defer pc.Close()
	}
	if err := errors.Join(err, r.err); err != nil {
		return "", err
	}
	select {
	case s := <-heard:
		if s != "hello" {
			t.Error(s)
		}
	case <-time.After(10 * time.Second):
		t.Error("nothing heard")
	}
	return Way(pc), nil
}

// server is a STUN and TURN server on this computer.
func server(t *testing.T) string {
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s, err := turn.NewServer(turn.ServerConfig{
		Realm: "test",
		AuthHandler: func(r *turn.RequestAttributes) (string, []byte, bool) {
			return r.Username, turn.GenerateAuthKey(r.Username, r.Realm, "secret"), r.Username == "me"
		},
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: c, RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{
			RelayAddress: net.IPv4(127, 0, 0, 1), Address: "127.0.0.1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return c.LocalAddr().String()
}

func TestConnect(t *testing.T) {
	s := server(t)
	near := Settings{STUN: []string{s}}
	if way, err := pair(t, near, near); err != nil || way != "network" {
		t.Error(way, err)
	}
	relay := Settings{TURN: "turn:" + s + "?transport=udp", User: "me", Password: "secret", OnlyTURN: true}
	if way, err := pair(t, relay, relay); err != nil || way != "relay" {
		t.Error(way, err)
	}
}

func TestNoServer(t *testing.T) {
	if _, err := (Settings{OnlyTURN: true}).config(); err == nil {
		t.Error("would have shown the address")
	}
}

// The other device goes away, or talks nonsense.
func TestBadOther(t *testing.T) {
	s := Settings{STUN: []string{server(t)}}
	setup := func(pc *webrtc.PeerConnection) error { _, err := pc.CreateDataChannel("x", nil); return err }
	for _, say := range []string{"", "nonsense", `{"description":{"type":"offer","sdp":"v=0"}}`, `{"description":{"type":"answer","sdp":"x"}}`,
		strings.Repeat(`{"candidate":{"candidate":"x"}}`, mostCandidates+1)} {
		x, y := net.Pipe()
		go func() {
			buf := make([]byte, 1<<16)
			y.Read(buf)
			go func() {
				for {
					if _, err := y.Read(buf); err != nil {
						return
					}
				}
			}()
			y.Write([]byte(say))
			if say == "" || say == "nonsense" {
				y.Close()
			}
		}()
		start := time.Now()
		if _, err := Connect(t.Context(), x, true, s, setup); err == nil || time.Since(start) > 5*time.Second {
			t.Errorf("%.40q: %v after %v", say, err, time.Since(start))
		}
		y.Close()
	}
	x, y := net.Pipe()
	defer y.Close()
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(200*time.Millisecond, cancel)
	if _, err := Connect(ctx, x, true, s, setup); err == nil {
		t.Error("went on after the end")
	}
}

func TestDial(t *testing.T) {
	a, b := net.Pipe()
	none := Settings{STUN: []string{"127.0.0.1:9"}}
	got := make(chan *Stream, 1)
	go func() { s, _ := Dial(t.Context(), b, false, none); got <- s }()
	x, err := Dial(t.Context(), a, true, none)
	y := <-got
	if err != nil || y == nil {
		t.Fatal(err)
	}
	want := make([]byte, 3<<20)
	rand.Read(want)
	go x.Write(want)
	have := make([]byte, len(want))
	if _, err := io.ReadFull(y, have); err != nil || !bytes.Equal(have, want) {
		t.Error("not the same", err)
	}
	x.Close()
	over := make(chan error, 1)
	go func() { _, err := y.Read(have); over <- err }()
	select {
	case err := <-over:
		if err == nil {
			t.Error("more than was sent")
		}
	case <-time.After(20 * time.Second):
		t.Error("the end is not noticed")
	}
	y.Close()
}
