// The core as a C library, for the graphical application. It is linked into
// the same process on Linux and Android. On Android, SyncService starts it and
// the window attaches to it.
package main

/*
#include <stdlib.h>
typedef void (*sg_receiver)(void *context, const char *json);
static inline void sg_deliver(sg_receiver f, void *context, const char *json) { f(context, json); }
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"personalsync/app"
	"personalsync/profile"
)

var (
	mu       sync.Mutex // for running, networks
	running  *app.App
	failure  error // of the last start
	networks []netip.Prefix
	logFile  *os.File

	outMu    sync.Mutex // for receiver, and one message at a time
	receiver C.sg_receiver
	context  unsafe.Pointer
	kick     = make(chan struct{}, 1)

	once  sync.Once
	tried = make(chan struct{}) // closed after the first start
)

func main() {}

func deliver(b []byte) {
	s := C.CString(string(b))
	defer C.free(unsafe.Pointer(s))
	outMu.Lock()
	defer outMu.Unlock()
	if receiver != nil {
		C.sg_deliver(receiver, context, s)
	}
}

type settings struct {
	Dir string `json:"dir"` // for everything; else profile.Default
	// Only with Dir, for what does not belong there.
	State   string `json:"state"`
	Runtime string `json:"runtime"`
	Name    string `json:"name"` // for the first start
	// Networks are this device's addresses, such as "192.168.1.5/24", where
	// Go cannot find out.
	Networks []string `json:"networks"`
	NoTor    bool     `json:"noTor"`
	NoApps   bool     `json:"noApps"` // no services for other programs
	TLS      bool     `json:"tls"`
}

// sg_start starts the core. It returns NULL, or what went wrong, to be freed
// with sg_free. "shown" means that the program was running already, and now
// shows its window. f gets answers to sg_call, and events such as
// {"event":"changed"}. It is called
// from any thread.
//
//export sg_start
func sg_start(options *C.char, f C.sg_receiver, ctx unsafe.Pointer) *C.char {
	mu.Lock()
	failure = start(C.GoString(options))
	mu.Unlock()
	once.Do(func() { close(tried) })
	return sg_attach(f, ctx)
}

// sg_attach sets the receiver of a core that something else starts. It waits
// for that, and returns the same as sg_start.
//
//export sg_attach
func sg_attach(f C.sg_receiver, ctx unsafe.Pointer) *C.char {
	<-tried
	mu.Lock()
	defer mu.Unlock()
	if failure != nil {
		return C.CString(failure.Error())
	}
	if f != nil {
		outMu.Lock()
		receiver, context = f, ctx
		outMu.Unlock()
	}
	return nil
}

// sg_detach leaves the core running. The receiver is not called again.
//
//export sg_detach
func sg_detach() {
	outMu.Lock()
	receiver = nil
	outMu.Unlock()
}

func start(options string) error {
	if running != nil {
		return nil
	}
	var s settings
	if err := json.Unmarshal([]byte(options), &s); err != nil {
		return err
	}
	place, err := profile.Default()
	if s.Dir != "" {
		place, err = profile.At(s.Dir), nil
		if s.State != "" {
			place.State = s.State
		}
		if s.Runtime != "" {
			place.Runtime = s.Runtime
		}
	}
	if err != nil {
		return err
	}
	_, err = os.Stat(filepath.Join(place.Data, "device_name"))
	fresh := os.IsNotExist(err)
	p, err := profile.OpenAt(place)
	if err != nil {
		return err
	}
	if fresh && s.Name != "" {
		p.SetName(s.Name)
	}
	// Started a second time: show the window of the first.
	if err := app.Ask(p, app.Request{Do: "show"}, nil); err == nil {
		return errors.New("shown")
	} else if !errors.Is(err, app.ErrNotRunning) {
		return fmt.Errorf("this profile is in use: %w", err)
	}
	// Only the log of the last two runs is kept.
	name := filepath.Join(p.State, "log")
	os.Rename(name, name+".old")
	if logFile, err = os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err != nil {
		return err
	}
	o := app.Defaults()
	o.Log = slog.New(slog.NewTextHandler(logFile, nil))
	slog.SetDefault(o.Log)
	o.Tor, o.TLS = !s.NoTor, s.TLS
	o.Must = map[string]bool{"tor": s.NoTor, "tls": s.TLS}
	if s.NoApps {
		for _, name := range []string{"dav", "ldap", "imap", "smtp"} {
			o.Must[name] = true
		}
		o.DAV, o.LDAP, o.IMAP, o.SMTP = "", "", "", ""
	}
	if s.Networks != nil {
		setNetworks(s.Networks)
		o.Networks = func() []netip.Prefix {
			outMu.Lock()
			defer outMu.Unlock()
			return networks
		}
	}
	o.Changed = func() {
		select {
		case kick <- struct{}{}:
		default:
		}
	}
	o.Notify = showNote
	o.Show = func() { deliver([]byte(`{"event":"show"}`)) }
	a, err := app.Start(p, o)
	if err != nil {
		return err
	}
	running = a
	go func() {
		for {
			select {
			case <-kick:
				deliver([]byte(`{"event":"changed"}`))
			case <-a.Done():
				b, _ := json.Marshal(map[string]string{"event": "stopped", "log": name})
				deliver(b)
				return
			}
		}
	}()
	return nil
}

func setNetworks(list []string) {
	var l []netip.Prefix
	for _, s := range list {
		if p, err := netip.ParsePrefix(s); err == nil && p.Addr().IsGlobalUnicast() {
			l = append(l, p)
		}
	}
	outMu.Lock()
	networks = l
	outMu.Unlock()
}

// sg_networks tells that this device's addresses have changed.
//
//export sg_networks
func sg_networks(list *C.char) {
	var l []string
	if json.Unmarshal([]byte(C.GoString(list)), &l) == nil {
		setNetworks(l)
	}
}

// sg_call passes on a request. It returns at once.
//
//export sg_call
func sg_call(request *C.char) {
	b := []byte(C.GoString(request))
	mu.Lock()
	a := running
	mu.Unlock()
	go func() {
		if a != nil {
			deliver(a.CallJSON(b))
		}
	}()
}

// sg_stop ends everything, and waits for it. The receiver is not called again.
//
//export sg_stop
func sg_stop() {
	mu.Lock()
	defer mu.Unlock()
	sg_detach()
	if running != nil {
		running.Stop()
		running = nil
	}
	if logFile != nil {
		logFile.Close()
	}
}

//export sg_free
func sg_free(s *C.char) { C.free(unsafe.Pointer(s)) }
