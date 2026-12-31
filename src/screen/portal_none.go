//go:build !pipewire

package screen

import (
	"context"

	"personalsync/remote"
)

const hasPortal = false

func openPortal(context.Context, remote.Tokens) (Source, error) { return nil, ErrNone }
