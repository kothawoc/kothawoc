package store

import (
	"io"
	"os"
	"strings"

	"github.com/mjl-/mox/mlog"
	"github.com/mjl-/mox/moxio"
)

// This file is not part of mox. It was added for personalsync, which keeps the
// messages elsewhere.

// MessageFile is an open message file.
type MessageFile interface {
	io.ReaderAt
	io.Closer
}

// MessageFiles, if set, reads and writes the message files in place of mox. It
// must be set before an account is opened. Removing them stays with mox.
var MessageFiles interface {
	// Add stores what is in src as a new file.
	Add(path string, src *os.File) error
	Copy(dst, src string) error
	Open(path string) (MessageFile, error)
}

func addMessageFile(log mlog.Log, path string, src *os.File) error {
	if MessageFiles != nil {
		return MessageFiles.Add(path, src)
	}
	return moxio.LinkOrCopy(log, path, src.Name(), &moxio.AtReader{R: src}, true)
}

// CopyMessageFile gives a message file a second name.
func CopyMessageFile(log mlog.Log, dst, src string, sync bool) error {
	if MessageFiles != nil {
		return MessageFiles.Copy(dst, src)
	}
	return moxio.LinkOrCopy(log, dst, src, nil, sync)
}

func openMessageFile(path string) (MessageFile, error) {
	if MessageFiles != nil {
		return MessageFiles.Open(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return f, nil
}

const memoryName = "memory:"

// inMemory reports whether a temporary file has no name on a disk.
func inMemory(f *os.File) bool { return strings.HasPrefix(f.Name(), memoryName) }

func messageFileSize(path string) (int64, error) {
	f, err := openMessageFile(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	st, err := f.(interface{ Stat() (os.FileInfo, error) }).Stat()
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}
