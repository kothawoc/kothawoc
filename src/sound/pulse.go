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

const name = "PersonalSync"

func connect() (*pulse.Client, error) {
	c, err := pulse.NewClient(pulse.ClientApplicationName(name), pulse.ClientApplicationIconName("personalsync"), pulse.ClientTimeout(5*time.Second))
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
	return record(ctx, c, "@DEFAULT_MONITOR@", take)
}

func record(ctx context.Context, c *pulse.Client, source string, take func([]float32)) error {
	s, err := c.NewRecord(pulse.Float32Writer(func(b []float32) (int, error) { take(b); return len(b), nil }),
		pulse.RecordStereo, pulse.RecordSampleRate(Rate), pulse.RecordLatency(0.02), // the server may use seconds else
		pulse.RecordMediaName("To another device"),
		pulse.RecordRawOption(func(r *proto.CreateRecordStream) {
			r.SourceIndex, r.SourceName = proto.Undefined, source
		}))
	if err != nil {
		return err
	}
	defer s.Close()
	s.Start()
	return wait(ctx, s)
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
	return wait(ctx, s)
}

// stream is something that plays or records. Its error is only settled once it is closed.
type stream interface {
	Closed() bool
	Error() error
}

func wait(ctx context.Context, s stream) error {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if s.Closed() {
				return errors.Join(s.Error(), errors.New("the sound server has stopped"))
			}
		}
	}
}
