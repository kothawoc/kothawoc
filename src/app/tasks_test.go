package app

import (
	"sync"
	"sync/atomic"
	"testing"
)

// What is started while the app stops either ends before it does, or never begins.
func TestTasks(t *testing.T) {
	for range 300 {
		var l tasks
		var on atomic.Int64
		var over atomic.Bool
		var others sync.WaitGroup
		for range 4 {
			others.Go(func() {
				for range 20 {
					l.Go(func() {
						on.Add(1)
						if over.Load() {
							t.Error("began after the end")
						}
						l.Go(func() { on.Add(1); on.Add(-1) })
						on.Add(-1)
					})
				}
			})
		}
		l.Wait()
		if on.Load() != 0 {
			t.Fatal("still going on")
		}
		over.Store(true)
		l.Wait()
		others.Wait()
	}
}
