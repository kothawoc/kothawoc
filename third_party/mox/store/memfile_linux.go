package store

import (
	"os"

	"golang.org/x/sys/unix"
)

// memoryFile makes a file that is only in memory. Added for personalsync.
func memoryFile(name string) *os.File {
	fd, err := unix.MemfdCreate(name, unix.MFD_CLOEXEC)
	if err != nil {
		return nil
	}
	return os.NewFile(uintptr(fd), memoryName+name)
}
