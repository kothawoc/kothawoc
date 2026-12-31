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
	"personalsync/remote"
	"personalsync/vault"
)

var (
	mu       sync.Mutex // for running, networks
	running  *app.App
	options  settings // of the first start
	failure  error    // of the last start
	networks []netip.Prefix
	logFile  *profile.Log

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
	Number   string   `json:"number"` // to call, from a link
	NoApps   bool     `json:"noApps"` // no services for other programs
	TLS      bool     `json:"tls"`
	// Key protects the profile, where Go cannot use the system's key store.
	Key []byte `json:"key"`
	// Inbox is where files from other devices go, if not to the downloads.
	Inbox string `json:"inbox"`
}

// sg_start starts the core. It returns NULL, or what went wrong, to be freed
// with sg_free. "shown" means that the program was running already, and now
// shows its window. f gets answers to sg_call, and events such as
// {"event":"changed"}. It is called
// from any thread.
//
//export sg_start
func sg_start(json *C.char, f C.sg_receiver, ctx unsafe.Pointer) *C.char {
	mu.Lock()
	failure = first(C.GoString(json))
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
	if f != nil {
		outMu.Lock()
		receiver, context = f, ctx
		outMu.Unlock()
	}
	if failure != nil {
		return C.CString(explain(failure))
	}
	return nil
}

// sg_unlock tries again to start, with a recovery code or without. It answers
// with an event, {"event":"started"} or {"event":"failed","error":"..."}.
//
//export sg_unlock
func sg_unlock(code *C.char) {
	c := C.GoString(code)
	go func() {
		mu.Lock()
		if running == nil {
			failure = start(options, c)
		}
		err := failure
		mu.Unlock()
		answer(err)
	}()
}

// sg_start_over begins with a new identity, if the old one is locked. What
// cannot be opened is set aside. It answers like sg_unlock.
//
//export sg_start_over
func sg_start_over() {
	go func() {
		mu.Lock()
		if running == nil && locked(failure) {
			place, err := where(options)
			if err == nil {
				_, err = profile.StartOver(place)
			}
			if failure = err; err == nil {
				failure = start(options, "")
			}
		}
		err := failure
		mu.Unlock()
		answer(err)
	}()
}

func answer(err error) {
	out := map[string]string{"event": "started"}
	if err != nil {
		out = map[string]string{"event": "failed", "error": explain(err)}
	}
	b, _ := json.Marshal(out)
	deliver(b)
}

func locked(err error) bool { return errors.Is(err, vault.ErrLocked) || errors.Is(err, vault.ErrCode) }

// explain marks the problem that the user can solve with a recovery code.
func explain(err error) string {
	if locked(err) {
		return "locked:" + err.Error()
	}
	return err.Error()
}

// sg_detach leaves the core running. The receiver is not called again.
//
//export sg_detach
func sg_detach() {
	outMu.Lock()
	receiver = nil
	outMu.Unlock()
}

func first(b string) error {
	if running != nil {
		return nil
	}
	if err := json.Unmarshal([]byte(b), &options); err != nil {
		return err
	}
	setNetworks(options.Networks)
	return start(options, "")
}

func where(s settings) (profile.Place, error) {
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
	return place, err
}

func start(s settings, code string) error {
	place, err := where(s)
	if err != nil {
		return err
	}
	_, err = os.Stat(filepath.Join(place.Data, "device_name"))
	fresh := os.IsNotExist(err)
	keys := profile.Keys{Store: vault.System(), Code: code, Protect: s.Dir == ""}
	if len(s.Key) > 0 {
		keys.Store, keys.Protect = vault.Given(s.Key), true
	}
	p, err := profile.OpenWith(place, keys)
	if err != nil {
		return err
	}
	if fresh && s.Name != "" {
		p.SetName(s.Name)
	}
	// Started a second time: show the window of the first.
	if err := app.Ask(p, app.Request{Do: "show", Number: s.Number}, nil); err == nil {
		return errors.New("shown")
	} else if !errors.Is(err, app.ErrNotRunning) {
		return fmt.Errorf("this profile is in use: %w", err)
	}
	// Only the log of the last two runs is kept.
	if logFile, err = p.OpenLog(); err != nil {
		return err
	}
	o := app.Defaults()
	o.Log = slog.New(slog.NewTextHandler(logFile, nil))
	slog.SetDefault(o.Log)
	o.Tor, o.TLS = !s.NoTor, s.TLS
	o.Must = map[string]bool{"tor": s.NoTor, "tls": s.TLS}
	if s.NoApps {
		for _, name := range []string{"dav", "ldap", "nntp", "imap", "smtp"} {
			o.Must[name] = true
		}
		o.DAV, o.LDAP, o.NNTP, o.IMAP, o.SMTP = "", "", "", "", ""
	}
	if s.Networks != nil {
		o.Networks = func() []netip.Prefix {
			outMu.Lock()
			defer outMu.Unlock()
			return networks
		}
	}
	o.Reopened = func(p *profile.Profile) { // the files may be encrypted now, or not any more
		if err := logFile.Begin(p, false); err != nil {
			slog.Warn("the log stays where it was", "err", err)
		}
	}
	o.Changed = func() {
		select {
		case kick <- struct{}{}:
		default:
		}
	}
	o.Notify = showNote
	o.Phone = phoneData()
	if o.Inbox = s.Inbox; o.Inbox == "" {
		o.Inbox = app.Downloads()
	}
	desk(&o)
	o.Show = func(number string) {
		b, _ := json.Marshal(map[string]string{"event": "show", "number": number})
		deliver(b)
	}
	a, err := app.Start(p, o)
	if err != nil {
		return err
	}
	running = a
	go follow(a, logFile)
	return nil
}

// follow tells the window what happens, and starts the core again where a change
// needs that.
func follow(a *app.App, log *profile.Log) {
	for {
		select {
		case <-kick:
			deliver([]byte(`{"event":"changed"}`))
			continue
		case <-a.Done():
		}
		if !a.Again() {
			b, _ := json.Marshal(map[string]string{"event": "stopped", "log": log.Path()})
			deliver(b)
			return
		}
		deliver([]byte(`{"event":"busy"}`))
		mu.Lock()
		if running != a { // sg_stop was faster
			mu.Unlock()
			return
		}
		next, err := a.Restart()
		running, failure = next, err
		mu.Unlock()
		if err != nil {
			b, _ := json.Marshal(map[string]string{"event": "failed", "error": explain(err)})
			deliver(b)
			return
		}
		a = next
		deliver([]byte(`{"event":"started"}`))
	}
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
	go func() {
		mu.Lock() // also waits while it is busy, so not for the window
		a := running
		mu.Unlock()
		if a != nil {
			deliver(a.CallJSON(b))
		}
	}()
}

// sg_input passes on what the user does to control another device: its id, and
// a remote.Event. It returns at once, and keeps the order.
//
//export sg_input
func sg_input(id, event *C.char) {
	var e remote.Event
	if json.Unmarshal([]byte(C.GoString(event)), &e) != nil || !mu.TryLock() {
		return // while it starts or stops there is nothing to control
	}
	a := running
	mu.Unlock()
	if a != nil {
		a.Input(C.GoString(id), e)
	}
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
