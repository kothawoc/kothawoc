//go:build linux && !android

package sound

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"
)

func TestSpeakers(t *testing.T) {
	server(t)
	c, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.RawRequest(&proto.LoadModule{Name: "module-null-sink", Args: `sink_name=phones sink_properties="device.description='Head phones'"`}, &proto.LoadModuleReply{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var mu sync.Mutex
	var now []Speaker
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	wg.Go(func() {
		WatchSpeakers(ctx, func(l []Speaker) { mu.Lock(); now = l; mu.Unlock() })
	})
	find := func(id string) Speaker {
		mu.Lock()
		defer mu.Unlock()
		if i := slices.IndexFunc(now, func(s Speaker) bool { return s.ID == id }); i >= 0 {
			return now[i]
		}
		return Speaker{}
	}
	until := func(what string, f func() bool) {
		t.Helper()
		for range 100 {
			if f() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatal(what, now)
	}
	do := func(id, action string, v int) {
		t.Helper()
		if err := SetSpeaker(id, action, v); err != nil {
			t.Fatal(err)
		}
	}
	until("both", func() bool {
		return find("none").Used && find("phones") == Speaker{"phones", "Head phones", 100, false, false}
	})
	do("phones", "speaker", 0)
	until("changed", func() bool { return find("phones").Used && !find("none").Used })
	// The left one is half as loud, and stays so.
	if err := c.RawRequest(&proto.SetSinkVolume{SinkIndex: proto.Undefined, SinkName: "phones", ChannelVolumes: proto.ChannelVolumes{proto.VolumeNorm / 2, proto.VolumeNorm}}, nil); err != nil {
		t.Fatal(err)
	}
	do("phones", "loud", 40)
	until("quieter", func() bool { return find("phones").Volume == 40 })
	var s proto.GetSinkInfoReply
	c.RawRequest(&proto.GetSinkInfo{SinkIndex: proto.Undefined, SinkName: "phones"}, &s)
	if v := s.ChannelVolumes; len(v) != 2 || v[1] < 2*v[0]-2 || v[1] > 2*v[0]+2 {
		t.Error("balance", v)
	}
	do("phones", "silent", 1)
	until("silent", func() bool { return find("phones").Silent })
	do("phones", "silent", 0)
	do("phones", "loud", 0)
	until("0", func() bool { return find("phones").Volume == 0 })
	do("phones", "loud", 70)
	until("from 0", func() bool { return find("phones").Volume == 70 })
	if SetSpeaker("gone", "loud", 3) == nil || SetSpeaker("none", "eject", 0) == nil {
		t.Error("accepted")
	}

	// While the computer is kept silent, its sound still goes to the other one afterwards.
	q, err := silence(c)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if !find("phones").Used || find(q).ID != "" {
		t.Error("shows that it is silent")
	}
	do("none", "speaker", 0)
	until("told", func() bool { return find("none").Used })
	loud()
	until("as chosen meanwhile", func() bool { return find("none").Used })
}
