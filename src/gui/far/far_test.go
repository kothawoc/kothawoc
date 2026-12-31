package far

import (
	"bytes"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type core struct {
	mu      sync.Mutex
	events  func([]byte)
	did     chan string
	problem string
	p       Picture
}

func (c *core) Attach(f func([]byte)) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = f
	return c.problem
}
func (c *core) tell(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events([]byte(s))
}
func (c *core) Call(b []byte)             { c.did <- "call " + string(b); c.tell("answer to " + string(b)) }
func (c *core) Input(id string, e []byte) { c.did <- "input " + id + " " + string(e) }
func (c *core) Unlock(s string)           { c.did <- "unlock " + s }
func (c *core) StartOver()                { c.did <- "over" }
func (c *core) Picture() Picture          { c.mu.Lock(); defer c.mu.Unlock(); return c.p }

func TestFar(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w")
	events, quits := make(chan string, 5000), make(chan bool, 1)
	next := func(c chan string, want string) {
		t.Helper()
		select {
		case s := <-c:
			if s != want {
				t.Fatalf("%q, not %q", s, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no %q", want)
		}
	}
	c := &core{did: make(chan string, 5000), problem: "locked"}
	var s *Server
	go func() { // the window is there first
		time.Sleep(200 * time.Millisecond)
		x, err := Serve(path, c)
		if err != nil {
			t.Error(err)
		}
		c.mu.Lock()
		s = x
		c.mu.Unlock()
	}()
	w, problem := Connect(path, 5*time.Second, func(b []byte) { events <- string(b) }, func() { quits <- true })
	if problem != "locked" {
		t.Fatal(problem)
	}
	defer w.Close()
	w.Unlock("CODE")
	next(c.did, "unlock CODE")
	w.StartOver()
	next(c.did, "over")
	w.Input(`a"b`, []byte(`{"x":1}`))
	next(c.did, `input a"b {"x":1}`)
	for i := range 1000 {
		w.Call(fmt.Append(nil, i))
	}
	for i := range 1000 {
		next(c.did, fmt.Sprint("call ", i))
		next(events, fmt.Sprint("answer to ", i))
	}

	c.mu.Lock()
	c.p = Picture{1920, 1080, bytes.Repeat([]byte{1, 2, 3, 4}, 1920*1080)}
	c.mu.Unlock()
	began := time.Now()
	for range 20 {
		c.tell(`{"event":"picture"}`)
		next(events, `{"event":"picture"}`)
		if p := w.Picture(); p.W != 1920 || p.H != 1080 || !bytes.Equal(p.Pix, c.p.Pix) {
			t.Fatal(p.W, p.H, len(p.Pix))
		}
	}
	t.Log("each picture took", time.Since(began)/20)
	if w.Picture().W != 0 {
		t.Error("taken twice")
	}

	// The core ends by itself, and comes back.
	c.mu.Lock()
	c.problem = ""
	old := s
	c.mu.Unlock()
	old.ln.Close()
	old.now.close()
	next(events, `{"event":"busy"}`)
	s2, err := Serve(path, c)
	if err != nil {
		t.Fatal(err)
	}
	next(events, `{"event":"started"}`)
	w.Call([]byte("x"))
	next(events, "answer to x")

	// The user ends it.
	go s2.Close()
	select {
	case <-quits:
	case <-time.After(5 * time.Second):
		t.Fatal("the window stays")
	}
}

func TestNobody(t *testing.T) {
	if _, problem := Connect(filepath.Join(t.TempDir(), "w"), 300*time.Millisecond, nil, nil); problem == "" {
		t.Error("no problem")
	}
}
