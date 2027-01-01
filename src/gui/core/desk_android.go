package main

/*
#include <stdlib.h>
int sg_set_clipboard(const char *text, int size);
int sg_save_download(const char *path, int size);
*/
import "C"

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"unsafe"

	"personalsync/app"
	"personalsync/screen"
	"personalsync/screen/vp8"
)

func desk(o *app.Options) {
	calls := func(action, number string) error {
		_, err := androidData{}.call(phoneRequest{Do: "calls", Action: action, Number: number})
		return err
	}
	o.Play = playSound
	if a, err := (androidData{}).call(phoneRequest{Do: "capture", Action: "can"}); err == nil && a.FD == 0 {
		o.Record, o.RecordAsks = recordSound, true
		o.RecordOver = func() { androidData{}.call(phoneRequest{Do: "capture", Action: "stop"}) }
	}
	o.Remote, o.Touch = openHands, true
	if can, err := cameraDo("can"); err == nil && can == "yes" {
		o.Camera, o.TurnCamera = openOwnCamera, turnCamera
	}
	o.Screen, o.ScreenOver = openOwnScreen, ownScreenOver
	o.Compress = func() screen.Encoder { return vp8.NewEncoder(1920, 1000) }
	o.Expand = func() (screen.Decoder, error) { return vp8.NewDecoder() }
	o.ShowScreen = showScreen
	o.Battery = func() *app.Battery {
		a, _ := androidData{}.call(phoneRequest{Do: "battery"})
		return a.Battery
	}
	o.Ring = func(yes bool, by string) error {
		r := phoneRequest{Do: "find", Text: by}
		if yes {
			r.Action = "start"
		}
		_, err := androidData{}.call(r)
		return err
	}
	o.Media = func(player, action string, value int) error {
		_, err := androidData{}.call(phoneRequest{Do: "media", Action: action, Key: player, Value: value})
		return err
	}
	o.Mirror = func(action, key, text string) error {
		_, err := androidData{}.call(phoneRequest{Do: "mirror", Action: action, Key: key, Text: text})
		return err
	}
	if calls("", "") == nil { // not a tablet
		o.Calls = calls
		o.Text = func(number, text string) error {
			_, err := androidData{}.call(phoneRequest{Do: "text", Number: number, Text: text})
			return err
		}
		o.Texts = func(thread string, before int64, most int) ([]app.PhoneText, error) {
			a, err := androidData{}.call(phoneRequest{Do: "texts", Key: thread, Before: before, Value: most})
			return a.Texts, err
		}
		o.TextPicture = func(id string) ([]byte, error) {
			a, err := androidData{}.call(phoneRequest{Do: "text picture", Key: id})
			return a.Photo, err
		}
	}
	o.SetClipboard = func(text string) error {
		s := C.CString(text)
		defer C.free(unsafe.Pointer(s))
		if C.sg_set_clipboard(s, C.int(len(text))) == 0 {
			return errors.New("Android refused")
		}
		return nil
	}
	o.SetPicture = func(b []byte) error {
		_, err := androidData{}.call(phoneRequest{Do: "clip", Text: base64.StdEncoding.EncodeToString(b)})
		return err
	}
	// Only Java can put files with the downloads.
	o.Received = func(path string) error {
		s := C.CString(path)
		defer C.free(unsafe.Pointer(s))
		if C.sg_save_download(s, C.int(len(path))) == 0 {
			return errors.New("Android refused")
		}
		return nil
	}
}

func theApp() *app.App {
	<-tried
	mu.Lock()
	defer mu.Unlock()
	return running
}

// sg_request passes on a request and waits for the answer, to be freed.
//
//export sg_request
func sg_request(request *C.char) *C.char {
	b := []byte(C.GoString(request))
	a := theApp()
	if a == nil {
		out, _ := json.Marshal(map[string]string{"error": "PersonalSync is not running, or is locked"})
		return C.CString(string(out))
	}
	return C.CString(string(a.CallJSON(b)))
}

// sg_send_fd sends an open file, and closes it. It returns NULL, or what went
// wrong, to be freed.
//
//export sg_send_fd
func sg_send_fd(fd C.int, name, id *C.char) *C.char {
	f := os.NewFile(uintptr(fd), "shared")
	defer f.Close()
	i, err := f.Stat()
	if err == nil {
		if a := theApp(); a == nil {
			err = errors.New("PersonalSync is not running, or is locked")
		} else {
			err = a.SendFile(C.GoString(id), C.GoString(name), i.Size(), f)
		}
	}
	if err != nil {
		return C.CString(err.Error())
	}
	return nil
}
