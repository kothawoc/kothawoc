package main

/*
#include <stdlib.h>
void sg_show_note(const char *json, int size);
*/
import "C"

import (
	"encoding/json"
	"unsafe"

	"personalsync/app"
)

// showNote goes by way of Java, as there may be no window.
func showNote(n app.Note) error {
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	s := C.CString(string(b))
	defer C.free(unsafe.Pointer(s))
	C.sg_show_note(s, C.int(len(b)))
	return nil
}
