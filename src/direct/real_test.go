package direct

import (
	"os"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// With STUN=1 this asks real servers from the list, some picked at random.
func TestRealServers(t *testing.T) {
	if os.Getenv("STUN") == "" {
		t.Skip("only with STUN=1, as it uses the internet")
	}
	c, err := Settings{}.config()
	if err != nil {
		t.Fatal(err)
	}
	pc, err := webrtc.NewPeerConnection(c)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	found := make(chan bool, 1)
	start := time.Now()
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c != nil && c.Typ == webrtc.ICECandidateTypeSrflx {
			select {
			case found <- true:
			default:
			}
		}
	})
	pc.CreateDataChannel("x", nil)
	o, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.SetLocalDescription(o); err != nil {
		t.Fatal(err)
	}
	select {
	case <-found:
		t.Log("own address known after", time.Since(start).Round(time.Millisecond))
	case <-time.After(10 * time.Second):
		t.Error("no server told the address")
	}
}
