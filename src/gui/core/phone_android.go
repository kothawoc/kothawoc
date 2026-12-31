package main

/*
#include <stdlib.h>
char *sg_phone(const char *json, int size, int *got);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"unsafe"

	"personalsync/app"
	"personalsync/phone"
)

func phoneData() phone.System { return androidData{} }

// androidData calls PhoneData.java.
type androidData struct{}

type phoneRequest struct {
	Do        string     `json:"do"`
	URI       string     `json:"uri"`
	Columns   []string   `json:"columns"`
	Where     string     `json:"where"`
	Args      []string   `json:"args,omitempty"`
	Authority string     `json:"authority"`
	Action    string     `json:"action"` // for "calls"
	Number    string     `json:"number"`
	Key       string     `json:"key"` // for "mirror"
	Text      string     `json:"text"`
	Value     int        `json:"value"`
	X         float64    `json:"x"` // for "hands"
	Y         float64    `json:"y"`
	Ops       []phone.Op `json:"ops,omitempty"`
	ID        string     `json:"id"`
	Before    int64      `json:"before"` // for "texts"
}

type phoneAnswer struct {
	phone.Info
	Error   string          `json:"error"`
	Rows    []phone.Row     `json:"rows"`
	IDs     []string        `json:"ids"`
	Photo   []byte          `json:"photo"`
	Battery *app.Battery    `json:"battery"`
	FD      int             `json:"fd"`    // for "capture"
	State   string          `json:"state"` // for "screen"
	W       float64         `json:"w"`     // for "hands"
	H       float64         `json:"h"`
	Texts   []app.PhoneText `json:"texts"`
}

func (androidData) call(r phoneRequest) (a phoneAnswer, err error) {
	b, err := json.Marshal(r)
	if err != nil {
		return a, err
	}
	s := C.CString(string(b))
	defer C.free(unsafe.Pointer(s))
	var n C.int
	out := C.sg_phone(s, C.int(len(b)), &n)
	if out == nil {
		return a, errors.New("Android did not answer")
	}
	defer C.free(unsafe.Pointer(out))
	if err := json.Unmarshal(C.GoBytes(unsafe.Pointer(out), n), &a); err != nil {
		return a, err
	}
	if a.Error != "" {
		return a, errors.New(a.Error)
	}
	return a, nil
}

func (d androidData) Open() (phone.Info, error) {
	a, err := d.call(phoneRequest{Do: "open"})
	return a.Info, err
}

func (d androidData) Close() error {
	_, err := d.call(phoneRequest{Do: "close"})
	return err
}

func (d androidData) Query(uri string, columns []string, where string, args []string) ([]phone.Row, error) {
	a, err := d.call(phoneRequest{Do: "query", URI: uri, Columns: columns, Where: where, Args: args})
	return a.Rows, err
}

func (d androidData) Apply(authority string, ops []phone.Op) ([]string, error) {
	a, err := d.call(phoneRequest{Do: "apply", Authority: authority, Ops: ops})
	if err == nil && len(a.IDs) != len(ops) {
		err = errors.New("Android did not answer all")
	}
	return a.IDs, err
}

func (d androidData) Photo(id string) ([]byte, error) {
	a, err := d.call(phoneRequest{Do: "photo", ID: id})
	return a.Photo, err
}

// sg_phone_changed tells that an app changed the calendar or contacts.
//
//export sg_phone_changed
func sg_phone_changed() {
	go func() { // it can be busy, which must not stop the window
		mu.Lock()
		a := running
		mu.Unlock()
		if a != nil {
			a.PhoneChanged()
		}
	}()
}
