//go:build !linux

package store

import "os"

func memoryFile(string) *os.File { return nil }
