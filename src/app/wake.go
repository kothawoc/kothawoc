package app

import (
	"time"
)

const (
	clockEvery  = 20 * time.Second
	asleepFor   = 30 * time.Second // shorter than this does no harm to links
	wakeCheck   = 15 * time.Second // for an answer, through Tor
	networkBack = 5 * time.Second  // how long a network may take to be there
)

// watchClock notices when the device has slept: the clock on the wall went on, and that
// of the program did not. Links may be dead then without anybody having said so.
func (a *App) watchClock() {
	for last := time.Now(); sleep(a.ctx, clockEvery); {
		now := time.Now()
		if slept := now.Round(0).Sub(last.Round(0)) - now.Sub(last); slept > asleepFor {
			a.log.Info("woken up", "asleep", slept.Round(time.Second))
			a.wake()
		}
		last = now
	}
}

// wake checks all links, and lets everything that waits before it tries again do so now.
func (a *App) wake() {
	a.mu.Lock()
	close(a.woken)
	a.woken = make(chan struct{})
	a.mu.Unlock()
	a.node.Check(wakeCheck)
	a.soon("send again", func() {
		if sleep(a.ctx, networkBack) {
			a.sender.Again()
		}
	})
}

// wakes returns a channel that is closed when the device wakes up.
func (a *App) wakes() <-chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.woken
}
