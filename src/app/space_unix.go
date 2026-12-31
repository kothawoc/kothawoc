//go:build unix

package app

import "golang.org/x/sys/unix"

func freeSpace(dir string) (int64, error) {
	var s unix.Statfs_t
	err := unix.Statfs(dir, &s)
	return int64(s.Bavail) * int64(s.Bsize), err
}

func syncAll() { unix.Sync() }
