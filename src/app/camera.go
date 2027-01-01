package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"personalsync/identity"
	"personalsync/link"
	"personalsync/screen"
)

// cameraService offers the pictures of a phone's camera, as a stream of package
// screen. It only ever begins on the phone, so nobody can look through it from
// elsewhere. The other device makes a camera of it for its programs.
const cameraService = "camera@personalsync.v1"

// cameraAgain says that it goes on after a link was lost.
const cameraAgain = "again"

// cameraWait is how long a lost link may take to come back.
var cameraWait = time.Minute

// CameraOut is a camera for the programs on this device.
type CameraOut interface {
	Show(screen.Picture)
	Close()
}

// filming is the camera of this device while another one has it.
type filming struct {
	to   identity.ID
	stop context.CancelFunc
	done chan struct{}
}

// giveCamera makes the camera of this device one of another. It returns once that
// works. The user does that here, each time.
func (a *App) giveCamera(id string) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if a.o.Camera == nil || a.o.Compress == nil {
		return errors.New("this device has no camera for that")
	}
	a.stopCamera()
	to, _ := identity.ParseOnion(id)
	ctx, stop := context.WithCancel(a.ctx)
	f := &filming{to: to, stop: stop, done: make(chan struct{})}
	a.mu.Lock()
	if a.filming != nil {
		a.mu.Unlock()
		stop()
		return errors.New("it is busy with the last change")
	}
	a.filming = f
	a.mu.Unlock()
	a.changed()
	begun := make(chan error, 1)
	a.wg.Go(func() {
		err := a.film(ctx, to, func() {
			select {
			case begun <- nil:
			default:
			}
		})
		stop()
		a.mu.Lock()
		if a.filming == f {
			a.filming = nil
		}
		a.mu.Unlock()
		close(f.done)
		a.changed()
		a.log.Info("camera no longer given", "device", to.Fingerprint(), "err", err)
		select {
		case begun <- err:
		default:
		}
	})
	return a.named(to, <-begun)
}

// stopCamera ends it, and waits until the camera is off.
func (a *App) stopCamera() {
	a.mu.Lock()
	f := a.filming
	a.mu.Unlock()
	if f != nil {
		f.stop()
		<-f.done
	}
}

func (a *App) film(ctx context.Context, to identity.ID, begun func()) error {
	// First whether the other one can, so that the camera is not switched on for nothing.
	ch, err := a.openCamera(ctx, to, "")
	if err != nil {
		return err
	}
	src, err := a.o.Camera(ctx)
	if err != nil {
		ch.Close()
		return err
	}
	defer src.Close()
	a.log.Info("gives its camera", "device", to.Fingerprint())
	begun()
	for {
		e := a.o.Compress()
		err := screen.Send(ctx, ch, src, e)
		e.Close()
		if ctx.Err() != nil || !errors.Is(err, io.EOF) {
			return err
		}
		// Either the link is gone, or it was ended there, which it says.
		lost := time.Now()
		for {
			if ch, err = a.openCamera(ctx, to, cameraAgain); err == nil {
				break
			}
			var no refused
			if errors.As(err, &no) || a.trusted(to.Onion()) != nil || time.Since(lost) > cameraWait || !sleep(ctx, time.Second) {
				return err
			}
		}
	}
}

// openCamera asks the other device to take the pictures.
func (a *App) openCamera(ctx context.Context, to identity.ID, how string) (link.Channel, error) {
	ch, err := a.node.Open(to, cameraService, []byte(how))
	if errors.Is(err, link.ErrNotLinked) {
		return nil, errAway
	}
	if err != nil {
		return nil, err
	}
	defer context.AfterFunc(ctx, func() { ch.Close() })()
	wait := time.AfterFunc(30*time.Second, func() { ch.Close() })
	defer wait.Stop()
	first := make([]byte, 1)
	if _, err := io.ReadFull(ch, first); err != nil {
		ch.Close()
		return nil, err
	}
	if first[0] != 0 {
		rest, _ := io.ReadAll(io.LimitReader(ch, 300))
		ch.Close()
		return nil, refused(clean(string(first)+string(rest), 200, false))
	}
	return ch, nil
}

func (a *App) receiveCamera(l *link.Link, ch link.Channel, extra []byte) {
	defer ch.Close()
	if !a.Profile.Trusted(l.Peer) {
		return
	}
	if a.o.ShowCamera == nil || a.o.Expand == nil {
		fmt.Fprint(ch, "that device cannot offer a camera to its programs")
		return
	}
	id := l.Peer.Onion()
	ctx, stop := context.WithCancel(a.ctx)
	defer stop()
	// One from each. A new one takes the place of one that hangs.
	me := &filming{to: l.Peer, stop: stop, done: make(chan struct{})}
	defer close(me.done)
	a.mu.Lock()
	if string(extra) != cameraAgain {
		delete(a.cameraEnded, id)
	} else if a.cameraEnded[id] {
		a.mu.Unlock()
		fmt.Fprint(ch, "it was ended there")
		return
	}
	old := a.cameras[id]
	a.cameras[id] = me
	a.mu.Unlock()
	if old != nil {
		old.stop()
		<-old.done
	}
	defer func() {
		a.mu.Lock()
		if a.cameras[id] == me {
			delete(a.cameras, id)
		}
		a.mu.Unlock()
		a.changed()
	}()
	d, err := a.o.Expand()
	if err != nil {
		fmt.Fprint(ch, clean(err.Error(), 200, false))
		return
	}
	defer d.Close()
	out, err := a.o.ShowCamera(DeviceName(a.Profile, l.Peer))
	if err != nil {
		fmt.Fprint(ch, clean(err.Error(), 200, false))
		return
	}
	defer out.Close()
	if _, err := ch.Write([]byte{0}); err != nil {
		return
	}
	a.log.Info("has a camera", "device", l.Peer.Fingerprint())
	a.changed()
	err = screen.Receive(ctx, ch, d, out.Show)
	a.log.Info("camera is gone", "device", l.Peer.Fingerprint(), "err", err)
}

func (a *App) cameraDo(r Request) error {
	switch r.Action {
	case "give":
		return a.giveCamera(r.ID)
	case "stop": // that of this device, or of another one here
		a.stopCamera()
		a.mu.Lock()
		f := a.cameras[r.ID]
		if f != nil {
			a.cameraEnded[r.ID] = true
		}
		a.mu.Unlock()
		if f != nil {
			f.stop()
		}
		return nil
	case "turn":
		if a.o.TurnCamera == nil {
			return errors.New("this device has no camera for that")
		}
		return a.o.TurnCamera()
	}
	return errors.New("not understood")
}

// cameraState fills in what is about cameras. a.mu is held.
func (a *App) cameraState(s *State) {
	s.HasCamera = a.o.Camera != nil
	if a.filming != nil {
		s.Filming = a.filming.to.Onion()
	}
	for i := range s.Devices {
		id := s.Devices[i].ID
		s.Devices[i].TakesCamera = a.statuses[id].Camera
		s.Devices[i].IsCamera = a.cameras[id] != nil
	}
}
