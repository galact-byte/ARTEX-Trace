package server

import (
	"context"
	"sync"
	"time"
)

// Each generation wakes every idle worker; a buffered channel would wake only one.
// Take a snapshot before querying the frontier so a concurrent insert cannot be lost.
type workNotifier struct {
	mu sync.Mutex
	ch chan struct{}
}

func (n *workNotifier) snapshot() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ch == nil {
		n.ch = make(chan struct{})
	}
	return n.ch
}

func (n *workNotifier) signal() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ch != nil {
		close(n.ch)
	}
	n.ch = make(chan struct{})
}

func waitForWork(ctx context.Context, wake <-chan struct{}, fallback time.Duration) (cancelled bool) {
	if ctx.Err() != nil {
		return true
	}
	timer := time.NewTimer(fallback)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return true
	case <-wake:
	case <-timer.C:
	}
	return ctx.Err() != nil
}
