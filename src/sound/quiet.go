//go:build linux && !android

package sound

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/jfreymuth/pulse/proto"
)

// To keep this computer silent while its sound plays elsewhere, all goes to a
// loudspeaker that does not exist. The real one is not muted: some of them would
// then give nothing to record either.

const (
	nowhere     = "personalsync_elsewhere_" // and the number of the process
	application = "application.name"
)

var quiet struct {
	sync.Mutex
	users  int
	sink   string // that does not exist
	real   string // the one that was used before
	module uint32
}

// RecordQuiet is Record, but nothing is heard here meanwhile.
func RecordQuiet(ctx context.Context, take func([]float32)) error {
	c, err := connect()
	if err != nil {
		return err
	}
	defer c.Close()
	sink, err := silence(c)
	if err != nil {
		return fmt.Errorf("this computer cannot be kept silent: %w", err)
	}
	defer loud()
	go func() { // some programs remember which loudspeaker they had
		for ctx.Err() == nil {
			quiet.Lock()
			if quiet.users > 0 {
				part(c)
			}
			quiet.Unlock()
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}()
	return record(ctx, c, sink+".monitor", take)
}

func silence(c *pulse.Client) (string, error) {
	quiet.Lock()
	defer quiet.Unlock()
	if quiet.users > 0 {
		quiet.users++
		return quiet.sink, nil
	}
	tidy(c)
	var s proto.GetServerInfoReply
	if err := c.RawRequest(&proto.GetServerInfo{}, &s); err != nil {
		return "", err
	}
	if s.DefaultSinkName == "" {
		return "", errors.New("there is no loudspeaker")
	}
	sink := nowhere + strconv.Itoa(os.Getpid())
	var m proto.LoadModuleReply
	args := "sink_name=" + sink + " rate=" + strconv.Itoa(Rate) + ` sink_properties="device.description='PersonalSync: plays elsewhere'"`
	if err := c.RawRequest(&proto.LoadModule{Name: "module-null-sink", Args: args}, &m); err != nil {
		return "", err
	}
	if err := c.RawRequest(&proto.SetDefaultSink{SinkName: sink}, nil); err != nil {
		c.RawRequest(&proto.UnloadModule{ModuleIndex: m.ModuleIndex}, nil)
		return "", err
	}
	quiet.users, quiet.sink, quiet.real, quiet.module = 1, sink, s.DefaultSinkName, m.ModuleIndex
	part(c)
	return sink, nil
}

// loud undoes silence when nobody needs it any more.
func loud() {
	quiet.Lock()
	defer quiet.Unlock()
	if quiet.users--; quiet.users > 0 {
		return
	}
	c, err := connect() // the other one may have failed
	if err != nil {
		return
	}
	defer c.Close()
	var s proto.GetServerInfoReply
	if c.RawRequest(&proto.GetServerInfo{}, &s) == nil && s.DefaultSinkName == quiet.sink { // or the user has chosen another
		if c.RawRequest(&proto.SetDefaultSink{SinkName: quiet.real}, nil) == nil {
			s.DefaultSinkName = quiet.real
		}
	}
	move(c, quiet.sink, s.DefaultSinkName, true, true)
	c.RawRequest(&proto.UnloadModule{ModuleIndex: quiet.module}, nil)
}

// part keeps what comes from other devices where it can be heard. The server moves
// some of it along with the rest.
func part(c *pulse.Client) {
	move(c, quiet.real, quiet.sink, true, false)
	move(c, quiet.sink, quiet.real, false, true)
}

// move takes what plays with one loudspeaker to another: that of other programs,
// or of this one.
func move(c *pulse.Client, from, to string, others, own bool) {
	var sink proto.GetSinkInfoReply
	if c.RawRequest(&proto.GetSinkInfo{SinkIndex: proto.Undefined, SinkName: from}, &sink) != nil {
		return
	}
	var all proto.GetSinkInputInfoListReply
	if c.RawRequest(&proto.GetSinkInputInfoList{}, &all) != nil {
		return
	}
	for _, i := range all {
		if i.SinkIndex != sink.SinkIndex {
			continue
		}
		if mine := i.Properties[application].String() == name; mine && own || !mine && others {
			c.RawRequest(&proto.MoveSinkInput{SinkInputIndex: i.SinkInputIndex, DeviceIndex: proto.Undefined, DeviceName: to}, nil)
		}
	}
}

// Tidy makes the computer heard again if this program ended without doing so.
func Tidy() {
	if c, err := connect(); err == nil {
		tidy(c)
		c.Close()
	}
}

func tidy(c *pulse.Client) {
	var all proto.GetModuleInfoListReply
	if c.RawRequest(&proto.GetModuleInfoList{}, &all) != nil {
		return
	}
	for _, m := range all {
		_, rest, ok := strings.Cut(m.ModuleArgs, "sink_name="+nowhere)
		if !ok || m.ModuleName != "module-null-sink" {
			continue
		}
		pid, _, _ := strings.Cut(rest, " ")
		if n, err := strconv.Atoi(pid); err != nil || n == os.Getpid() || !runs(n) {
			c.RawRequest(&proto.UnloadModule{ModuleIndex: m.ModuleIndex}, nil)
		}
	}
}

func runs(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	return err == nil && strings.HasPrefix(string(b), "personalsync")
}
