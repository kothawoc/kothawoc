// Package mount shows the synced folder as an ordinary one, for programs that
// know nothing about encryption.
package mount

import "errors"

// ErrMissing says that this system cannot do it.
var ErrMissing = errors.New("this system cannot show a folder of a program. On Linux the package is called fuse3")
