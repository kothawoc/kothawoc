//go:build !linux || android

package mount

import (
	"io"
	"log/slog"

	"personalsync/disk"
)

// Open shows d at the folder at.
func Open(disk.FS, string, *slog.Logger) (io.Closer, error) { return nil, ErrMissing }
