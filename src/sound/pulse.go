//go:build linux && !android

package sound

import (
	"context"
	"errors"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/jfreymuth/pulse/proto"
)

// The sound servers of Linux desktops are PipeWire and PulseAudio. Both speak the
// protocol of the latter.

func connect() (*pulse.Client, error) {
	c, err := pulse.NewClient(pulse.ClientApplicationName("PersonalSync"), pulse.ClientApplicationIconName("personalsync"), pulse.ClientTimeout(5*time.Second))
	if err != nil {
		return nil, errors.New("there is no sound server here")
	}
	return c, nil
}

// Possible tells whether there is a sound server.
func Possible() bool {
	c, err := connect()
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Record gives all that this computer plays, whichever loudspeaker it uses.
func Record(ctx context.Context, take func([]float32)) error {
	c, err := connect()
	if err != nil {
		return err
	}
	defer c.Close()
	s, err := c.NewRecord(pulse.Float32Writer(func(b []float32) (int, error) { take(b); return len(b), nil }),
		pulse.RecordStereo, pulse.RecordSampleRate(Rate), pulse.RecordLatency(0.02), // the server may use seconds else
		pulse.RecordMediaName("To another device"),
		pulse.RecordRawOption(func(r *proto.CreateRecordStream) {
			r.SourceIndex, r.SourceName = proto.Undefined, "@DEFAULT_MONITOR@"
		}))
	if err != nil {
		return err
	}
	defer s.Close()
	s.Start()
	return wait(ctx, func() (bool, error) { return s.Closed(), s.Error() })
}

// Play plays on this computer.
func Play(ctx context.Context, fill func([]float32)) error {
	c, err := connect()
	if err != nil {
		return err
	}
	defer c.Close()
	s, err := c.NewPlayback(pulse.Float32Reader(func(b []float32) (int, error) { fill(b); return len(b), nil }),
		pulse.PlaybackStereo, pulse.PlaybackSampleRate(Rate), pulse.PlaybackLatency(0.05), pulse.PlaybackMediaName("From another device"))
	if err != nil {
		return err
	}
	defer s.Close()
	s.Start()
	return wait(ctx, func() (bool, error) { return s.Closed(), s.Error() })
}

func wait(ctx context.Context, look func() (bool, error)) error {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if closed, err := look(); err != nil || closed {
				return errors.Join(err, errors.New("the sound server has stopped"))
			}
		}
	}
}
