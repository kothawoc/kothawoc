package profile

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"

	"personalsync/disk"
)

const (
	logName   = "log"
	sealedLog = "log.encrypted"
	oldLog    = ".old"
	crashLog  = "crash"
	mostCrash = 100_000
)

// Log is a file with what happened, encrypted if all files are. What is written at
// once is one entry. That of the last run is kept too.
type Log struct {
	mu   sync.Mutex
	f    *os.File
	name string
	seal disk.Lines
}

// OpenLog begins a new log.
func (p *Profile) OpenLog() (*Log, error) {
	l := &Log{}
	return l, l.Begin(p, true)
}

// Begin continues in the file that fits how the profile is stored now. The other kind
// is deleted. If fresh is set, a new file is begun in any case.
func (l *Log) Begin(p *Profile, fresh bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := p.Storage()
	name, other := filepath.Join(p.State, logName), filepath.Join(p.State, sealedLog)
	if s.Encrypted {
		name, other = other, name
	}
	if name == l.name && !fresh {
		return nil
	}
	var seal disk.Lines
	var err error
	if s.Encrypted {
		if seal.Key, err = s.key("log", 32); err != nil {
			return err
		}
	}
	if err := os.Rename(name, name+oldLog); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if l.f != nil {
		l.f.Close()
	}
	l.f, l.name, l.seal = f, name, seal
	os.Remove(other)
	os.Remove(other + oldLog)
	return nil
}

// WatchCrash puts what is known of a crash of the run before into the log, and keeps that
// of this one. It says which functions were running, not with what.
func (l *Log) WatchCrash(p *Profile) error {
	name := filepath.Join(p.State, crashLog)
	if b, err := os.ReadFile(name); err == nil && len(b) > 0 {
		l.Write(append([]byte("The last run ended by a fault in the program:\n"), b[:min(len(b), mostCrash)]...))
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close() // the runtime has a copy
	return debug.SetCrashOutput(f, debug.CrashOptions{})
}

// Path is where the log can be read, or "" if it is encrypted.
func (l *Log) Path() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seal.Key != nil {
		return ""
	}
	return l.name
}

func (l *Log) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return 0, fs.ErrClosed
	}
	if l.seal.Key == nil {
		return l.f.Write(b)
	}
	c, err := l.seal.Seal(b)
	if err != nil {
		return 0, err
	}
	if _, err := l.f.Write(append(c, '\n')); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	f := l.f
	l.f = nil
	return f.Close()
}

// ReadLog writes the log to w, or that of the run before.
func (p *Profile) ReadLog(w io.Writer, old bool) error {
	s := p.Storage()
	name := logName
	if s.Encrypted {
		name = sealedLog
	}
	if old {
		name += oldLog
	}
	f, err := os.Open(filepath.Join(p.State, name))
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("there is no log: only the application keeps one")
	} else if err != nil {
		return err
	}
	defer f.Close()
	if !s.Encrypted {
		_, err := io.Copy(w, f)
		return err
	}
	var seal disk.Lines
	if seal.Key, err = s.key("log", 32); err != nil {
		return err
	}
	for r := bufio.NewReader(f); ; {
		line, end := r.ReadBytes('\n')
		if line = bytes.TrimSuffix(line, []byte("\n")); len(line) > 0 {
			b, err := seal.Open(line)
			if err != nil {
				b = []byte("(damaged)\n") // such as one that a crash has cut
			}
			if _, err := w.Write(b); err != nil {
				return err
			}
		}
		if end == io.EOF {
			return nil
		} else if end != nil {
			return end
		}
	}
}
