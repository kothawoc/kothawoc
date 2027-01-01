package app

import "sync"

// tasks are what goes on in the background. Unlike with a sync.WaitGroup, one may
// be started while Wait waits, by another device for example. Once there are none
// left, those that come later are not started.
type tasks struct {
	mu   sync.Mutex
	n    int
	over bool
	none chan struct{}
}

func (t *tasks) Go(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over && t.n == 0 {
		return
	}
	t.n++
	go func() {
		defer func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			if t.n--; t.n == 0 && t.none != nil {
				close(t.none)
				t.none = nil
			}
		}()
		f()
	}()
}

func (t *tasks) Wait() {
	t.mu.Lock()
	t.over = true
	if t.n > 0 && t.none == nil {
		t.none = make(chan struct{})
	}
	none := t.none
	t.mu.Unlock()
	if none != nil {
		<-none
	}
}
