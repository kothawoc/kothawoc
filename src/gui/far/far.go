// Package far lets the window and the core be in two processes, as on Android. There
// the window's process ends whenever the user swipes it away, and the core must not.
//
// They talk over a socket that only this app can reach. Each message is a kind, a
// length and its content.
package far

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// Core is what the window needs of it.
type Core interface {
	// Attach waits for the core's start, and returns what went wrong with it, or "".
	// From then on events gets answers to Call and what happens, until Attach is called
	// again. It must not be kept waiting.
	Attach(events func([]byte)) string
	Call(request []byte)
	Input(id string, event []byte)
	Unlock(code string)
	StartOver()
	// Picture is the newest one of another screen, or has no width.
	Picture() Picture
}

// Picture has four bytes for each point.
type Picture struct {
	W, H int
	Pix  []byte
}

const (
	// From the window:
	kindCall, kindInput, kindUnlock, kindOver, kindWant = 'c', 'i', 'u', 'o', 'p'
	// From the core:
	kindReady, kindEvent, kindPicture, kindQuit = 'r', 'e', 'P', 'q'

	most    = 128 << 20
	waiting = 2000 // messages that a window may be behind
)

func write(w io.Writer, kind byte, parts ...[]byte) error {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	b := net.Buffers{binary.BigEndian.AppendUint32([]byte{kind}, uint32(n))}
	for _, p := range parts {
		b = append(b, p)
	}
	_, err := b.WriteTo(w)
	return err
}

func read(r *bufio.Reader) (kind byte, b []byte, err error) {
	var head [5]byte
	if _, err = io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > most {
		return 0, nil, errors.New("too long")
	}
	b = make([]byte, n)
	_, err = io.ReadFull(r, b)
	return head[0], b, err
}

type message struct {
	kind  byte
	parts [][]byte
}

// Server is the core's side.
type Server struct {
	ln   net.Listener
	core Core

	mu  sync.Mutex
	now *peer // the window
}

type peer struct {
	c    net.Conn
	out  chan message
	done chan struct{}
	once sync.Once
}

func (p *peer) close() { p.once.Do(func() { close(p.done); p.c.Close() }) }

// send never waits. A window that does not listen any more is given up.
func (p *peer) send(kind byte, parts ...[]byte) {
	select {
	case p.out <- message{kind, parts}:
	case <-p.done:
	default:
		p.close()
	}
}

// Serve listens for windows. Only the last one counts.
func Serve(path string, core Core) (*Server, error) {
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	s := &Server{ln: ln, core: core}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s, nil
}

// Close tells the window to end too.
func (s *Server) Close() {
	s.ln.Close()
	s.mu.Lock()
	p := s.now
	s.now = nil
	s.mu.Unlock()
	if p != nil {
		p.send(kindQuit)
		select { // the window closes it
		case <-p.done:
		case <-time.After(time.Second):
			p.close()
		}
	}
}

func (s *Server) serve(c net.Conn) {
	p := &peer{c: c, out: make(chan message, waiting), done: make(chan struct{})}
	defer p.close()
	s.mu.Lock()
	old := s.now
	s.now = p
	s.mu.Unlock()
	if old != nil {
		old.close()
	}
	go func() {
		defer p.close()
		for {
			select {
			case m := <-p.out:
				if write(c, m.kind, m.parts...) != nil {
					return
				}
			case <-p.done:
				return
			}
		}
	}()
	problem := s.core.Attach(func(b []byte) { p.send(kindEvent, b) })
	p.send(kindReady, []byte(problem))
	for in := bufio.NewReader(c); ; {
		kind, b, err := read(in)
		if err != nil {
			return
		}
		switch kind {
		case kindCall:
			s.core.Call(b)
		case kindInput:
			var id string
			dec := json.NewDecoder(bytes.NewReader(b))
			if dec.Decode(&id) == nil {
				s.core.Input(id, b[dec.InputOffset():])
			}
		case kindUnlock:
			s.core.Unlock(string(b))
		case kindOver:
			s.core.StartOver()
		case kindWant:
			x := s.core.Picture()
			size := binary.BigEndian.AppendUint32(nil, uint32(x.W))
			p.send(kindPicture, binary.BigEndian.AppendUint32(size, uint32(x.H)), x.Pix)
		}
	}
}

// Window is the window's side.
type Window struct {
	path   string
	events func([]byte)
	quit   func()

	mu      sync.Mutex
	c       net.Conn
	closed  bool
	picture Picture
}

// Connect waits for the core, and returns what went wrong with its start, or "". If the
// core ends by itself, events are told {"event":"busy"}, and when it is back what they
// are told after an unlock. quit is called if the user has ended it.
func Connect(path string, wait time.Duration, events func([]byte), quit func()) (*Window, string) {
	w := &Window{path: path, events: events, quit: quit}
	in, problem, err := w.dial(time.Now().Add(wait))
	if err != nil {
		return w, "the service does not answer: " + err.Error()
	}
	go w.run(in)
	return w, problem
}

func (w *Window) dial(until time.Time) (*bufio.Reader, string, error) {
	for {
		c, err := net.Dial("unix", w.path)
		if err == nil {
			w.mu.Lock()
			closed := w.closed
			w.c = c
			w.mu.Unlock()
			if closed {
				c.Close()
				return nil, "", net.ErrClosed
			}
			in := bufio.NewReader(c)
			for {
				kind, b, e := read(in)
				if err = e; err != nil {
					break
				}
				if kind == kindReady {
					return in, string(b), nil
				}
				w.take(kind, b)
			}
			c.Close()
		}
		w.mu.Lock()
		closed := w.closed
		w.mu.Unlock()
		if closed || !until.IsZero() && time.Now().After(until) {
			return nil, "", err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (w *Window) run(in *bufio.Reader) {
	for {
		for {
			kind, b, err := read(in)
			if err != nil {
				break
			}
			w.take(kind, b)
		}
		w.mu.Lock()
		closed := w.closed
		w.c.Close()
		w.mu.Unlock()
		if closed {
			return
		}
		w.events([]byte(`{"event":"busy"}`))
		again, problem, err := w.dial(time.Time{})
		if err != nil {
			return
		}
		in = again
		out := map[string]string{"event": "started"}
		if problem != "" {
			out = map[string]string{"event": "failed", "error": problem}
		}
		b, _ := json.Marshal(out)
		w.events(b)
	}
}

func (w *Window) take(kind byte, b []byte) {
	switch kind {
	case kindEvent:
		if string(b) == `{"event":"picture"}` {
			w.send(kindWant) // the window is told once it is here
			return
		}
		w.events(b)
	case kindPicture:
		if len(b) < 8 {
			return
		}
		p := Picture{int(binary.BigEndian.Uint32(b)), int(binary.BigEndian.Uint32(b[4:])), b[8:]}
		if p.W < 1 || p.H < 1 || p.W > 1<<15 || p.H > 1<<15 || len(p.Pix) != 4*p.W*p.H {
			return
		}
		w.mu.Lock()
		w.picture = p
		w.mu.Unlock()
		w.events([]byte(`{"event":"picture"}`))
	case kindQuit:
		w.quit()
	}
}

func (w *Window) send(kind byte, parts ...[]byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.c != nil && !w.closed {
		write(w.c, kind, parts...) // if that fails, run notices
	}
}

func (w *Window) Call(request []byte) { w.send(kindCall, request) }

func (w *Window) Input(id string, event []byte) {
	b, _ := json.Marshal(id)
	w.send(kindInput, b, event)
}

func (w *Window) Unlock(code string) { w.send(kindUnlock, []byte(code)) }
func (w *Window) StartOver()         { w.send(kindOver) }

// Picture returns the one that events told about, once.
func (w *Window) Picture() Picture {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.picture
	w.picture = Picture{}
	return p
}

// Close ends it, without the core.
func (w *Window) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.c != nil {
		w.c.Close()
	}
}
