//go:build linux && !android

package sound

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/jfreymuth/pulse/proto"
)

var news = make(chan struct{}, 1) // for the one that watches

func lookAgain() {
	select {
	case news <- struct{}{}:
	default:
	}
}

// WatchSpeakers tells what loudspeakers there are, and each time that something
// about them changes.
func WatchSpeakers(ctx context.Context, changed func([]Speaker)) {
	for ctx.Err() == nil {
		watchSpeakers(ctx, changed)
		changed(nil)
		select { // the server may come back
		case <-ctx.Done():
		case <-time.After(time.Minute):
		}
	}
}

func watchSpeakers(ctx context.Context, changed func([]Speaker)) error {
	c, err := connect()
	if err != nil {
		return err
	}
	defer c.Close()
	// That one listens to streams only, so there is another for this.
	closed := make(chan struct{})
	e, conn, err := proto.Connect("")
	if err != nil {
		return err
	}
	defer conn.Close()
	e.SetTimeout(5 * time.Second)
	e.SetCallback(func(m any) {
		switch m.(type) {
		case *proto.SubscribeEvent:
			lookAgain()
		case *proto.ConnectionClosed:
			close(closed)
		}
	})
	if err := e.Request(&proto.SetClientName{Props: proto.PropList{application: proto.PropListString(name)}}, &proto.SetClientNameReply{}); err != nil {
		return err
	}
	if err := e.Request(&proto.Subscribe{Mask: proto.SubscriptionMaskSink | proto.SubscriptionMaskServer}, nil); err != nil {
		return err
	}
	for {
		l, err := speakers(c)
		if err != nil {
			return err
		}
		changed(l)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-closed:
			return errors.New("the sound server has stopped")
		case <-news:
		}
		select { // a slider gives many at once
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func speakers(c *pulse.Client) ([]Speaker, error) {
	var s proto.GetServerInfoReply
	if err := c.RawRequest(&proto.GetServerInfo{}, &s); err != nil {
		return nil, err
	}
	var all proto.GetSinkInfoListReply
	if err := c.RawRequest(&proto.GetSinkInfoList{}, &all); err != nil {
		return nil, err
	}
	used := s.DefaultSinkName
	quiet.Lock()
	if quiet.users > 0 && used == quiet.sink {
		used = quiet.real
	}
	quiet.Unlock()
	var l []Speaker
	for _, x := range all {
		if strings.HasPrefix(x.SinkName, nowhere) {
			continue
		}
		name := x.Properties["device.description"].String()
		if name == "" {
			name = x.SinkName
		}
		l = append(l, Speaker{ID: x.SinkName, Name: name, Silent: x.Mute, Used: x.SinkName == used,
			Volume: min(100, int(loudest(x.ChannelVolumes).Norm()*100+.5))})
	}
	return l, nil
}

func loudest(v proto.ChannelVolumes) proto.Volume {
	if len(v) == 0 {
		return 0
	}
	return slices.Max(v)
}

// SetSpeaker does "speaker", which makes programs play there, "loud" with a volume
// in percent, or "silent" with 1 or 0.
func SetSpeaker(id, action string, value int) error {
	c, err := connect()
	if err != nil {
		return err
	}
	defer c.Close()
	var s proto.GetSinkInfoReply
	if strings.HasPrefix(id, nowhere) || c.RawRequest(&proto.GetSinkInfo{SinkIndex: proto.Undefined, SinkName: id}, &s) != nil {
		return errors.New("that loudspeaker is gone")
	}
	switch action {
	case "speaker":
		quiet.Lock()
		defer quiet.Unlock()
		if quiet.users > 0 { // what comes from other devices goes there now, and the rest afterwards
			move(c, quiet.real, id, false, true)
			quiet.real = id
			lookAgain()
			return nil
		}
		return c.RawRequest(&proto.SetDefaultSink{SinkName: id}, nil)
	case "loud":
		to, most := proto.Volume(min(100, max(0, value)))*proto.VolumeNorm/100, loudest(s.ChannelVolumes)
		v := slices.Clone(s.ChannelVolumes)
		for i := range v { // the balance stays
			if most == 0 {
				v[i] = to
			} else {
				v[i] = proto.Volume(uint64(v[i]) * uint64(to) / uint64(most))
			}
		}
		return c.RawRequest(&proto.SetSinkVolume{SinkIndex: proto.Undefined, SinkName: id, ChannelVolumes: v}, nil)
	case "silent":
		return c.RawRequest(&proto.SetSinkMute{SinkIndex: proto.Undefined, SinkName: id, Mute: value != 0}, nil)
	}
	return errors.New("not understood")
}
