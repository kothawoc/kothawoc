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
	"time"
	"unsafe"

	"kothawoc/app"
	"kothawoc/gui/far"
	"kothawoc/gui/i18n"
	"kothawoc/profile"
	"kothawoc/remote"
	"kothawoc/vault"
)

var (
	mu       sync.Mutex // for running, networks
	running  *app.App
	options  settings // of the first start
	failure  error    // of the last start
	networks []netip.Prefix
	logFile  *profile.Log

	outMu sync.Mutex   // for tell, and one message at a time
	tell  func([]byte) // the window, if there is one

	server *far.Server // for a window in another process
	window *far.Window // in such a process, which has no core

	kick = make(chan struct{}, 1)

	once  sync.Once
	tried = make(chan struct{}) // closed after the first start
)

func main() {}

func deliver(b []byte) {
	outMu.Lock()
	defer outMu.Unlock()
	if tell != nil {
		tell(b)
	}
}

// to makes a function of a receiver in C.
func to(f C.sg_receiver, ctx unsafe.Pointer) func([]byte) {
	if f == nil {
		return nil
	}
	return func(b []byte) {
		s := C.CString(string(b))
		defer C.free(unsafe.Pointer(s))
		C.sg_deliver(f, ctx, s)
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
	// Window, if set, is where a window in another process finds the core. See sg_connect.
	Window string `json:"window"`
}

// sg_start starts the core. It returns NULL, or what went wrong, to be freed
// with sg_free. "shown" means that the program was running already, and now
// shows its window. f gets answers to sg_call, and events such as
// {"event":"changed"}. It is called
// from any thread.
//
//export sg_start
func sg_start(json *C.char, f C.sg_receiver, ctx unsafe.Pointer) *C.char {
	options := C.GoString(json)
	listen(options)
	mu.Lock()
	failure = first(options)
	mu.Unlock()
	once.Do(func() { close(tried) })
	return problem(attach(to(f, ctx)))
}

// listen lets a window connect, which waits for the start then.
func listen(options string) {
	var s settings
	if json.Unmarshal([]byte(options), &s) != nil || s.Window == "" || server != nil {
		return
	}
	err := os.MkdirAll(filepath.Dir(s.Window), 0o700)
	if err == nil {
		server, err = far.Serve(s.Window, here{})
	}
	if err != nil {
		slog.Error("no window can connect", "err", err)
	}
}

// here is the core for a window that is not.
type here struct{}

func (here) Attach(f func([]byte)) string  { return attach(f) }
func (here) Call(b []byte)                 { call(b) }
func (here) Input(id string, event []byte) { input(id, event) }
func (here) Unlock(code string)            { unlock(code) }
func (here) StartOver()                    { startOver() }
func (here) Picture() far.Picture {
	p := newest()
	return far.Picture{W: p.W, H: p.H, Pix: p.Pix}
}

func problem(s string) *C.char {
	if s == "" {
		return nil
	}
	return C.CString(s)
}

// sg_connect is for a window in a process of its own, where all other functions then go
// to the core. It waits for that to start, and returns the same as sg_start.
//
//export sg_connect
func sg_connect(path *C.char, f C.sg_receiver, ctx unsafe.Pointer) *C.char {
	attached := to(f, ctx)
	outMu.Lock()
	tell = attached
	outMu.Unlock()
	w, s := far.Connect(C.GoString(path), time.Minute, deliver, func() { os.Exit(0) })
	window = w
	return problem(s)
}

// attach sets who is told what happens. It waits for the start, and returns what went
// wrong with that.
func attach(f func([]byte)) string {
	<-tried
	mu.Lock()
	defer mu.Unlock()
	if f != nil {
		outMu.Lock()
		tell = f
		outMu.Unlock()
	}
	if failure != nil {
		return explain(failure)
	}
	return ""
}

// sg_unlock tries again to start, with a recovery code or without. It answers
// with an event, {"event":"started"} or {"event":"failed","error":"..."}.
//
//export sg_unlock
func sg_unlock(code *C.char) {
	if c := C.GoString(code); window != nil {
		window.Unlock(c)
	} else {
		unlock(c)
	}
}

func unlock(c string) {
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
	if window != nil {
		window.StartOver()
	} else {
		startOver()
	}
}

func startOver() {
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
	tell = nil
	outMu.Unlock()
	if window != nil {
		window.Close()
	}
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
			os.Setenv("TMPDIR", s.Runtime) // Go does not see what Java set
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
	if err := logFile.WatchCrash(p); err != nil {
		slog.Warn("a crash will not be in the log", "err", err)
	}
	o := app.Defaults()
	o.Log = slog.New(slog.NewTextHandler(logFile, nil))
	slog.SetDefault(o.Log)
	o.Tor, o.TLS = !s.NoTor, s.TLS
	o.Must = map[string]bool{"tor": s.NoTor, "tls": s.TLS}
	if s.NoApps {
		for _, name := range []string{"dav", "ldap", "nntp", "matrix", "xmpp", "imap", "smtp", "syncthing"} {
			o.Must[name] = true
		}
		o.DAV, o.LDAP, o.NNTP, o.Matrix, o.XMPP, o.IMAP, o.SMTP, o.Syncthing = "", "", "", "", "", "", "", ""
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
	show := o.Notify
	o.Notify = func(n app.Note) error { return show(i18n.Note(n)) }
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

// sg_language sets the language of notifications, such as "de".
//
//export sg_language
func sg_language(code *C.char) {
	if err := i18n.Use(C.GoString(code)); err != nil {
		slog.Error("notifications stay in English", "err", err)
	}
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
	if b := []byte(C.GoString(request)); window != nil {
		window.Call(b)
	} else {
		call(b)
	}
}

func call(b []byte) {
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
	if id, b := C.GoString(id), []byte(C.GoString(event)); window != nil {
		window.Input(id, b)
	} else {
		input(id, b)
	}
}

func input(id string, event []byte) {
	var e remote.Event
	if json.Unmarshal(event, &e) != nil || !mu.TryLock() {
		return // while it starts or stops there is nothing to control
	}
	a := running
	mu.Unlock()
	if a != nil {
		a.Input(id, e)
	}
}

// sg_stop ends everything, and waits for it. The receiver is not called again.
//
//export sg_stop
func sg_stop() {
	if server != nil {
		server.Close()
	}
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
