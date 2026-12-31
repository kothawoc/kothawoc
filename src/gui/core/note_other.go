//go:build !android

package main

import (
	"encoding/json"

	"personalsync/app"
)

func showNote(n app.Note) error {
	b, err := json.Marshal(struct {
		Event string `json:"event"`
		app.Note
	}{"notify", n})
	if err == nil {
		deliver(b)
	}
	return err
}
