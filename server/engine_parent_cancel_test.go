package server

import (
	"context"
	"testing"
	"time"
)

func TestPlannerCancellationInterruptsDebounce(t *testing.T) {
	e := NewEngine(nil)
	e.debounce = 250 * time.Millisecond
	task := &Task{ID: "cancel-debounce", notify: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		e.plannerLoop(ctx, task)
		close(done)
	}()
	select {
	case task.notify <- struct{}{}:
	case <-time.After(time.Second):
		t.Fatal("planner did not accept notification")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
		<-done
		t.Fatal("cancelled planner waited for the debounce timer")
	}
}

func TestExecContextRejectsCancelledParentWithLiveCachedContext(t *testing.T) {
	e := NewEngine(nil)
	defer e.shutdown()
	cached := e.execContextFor(context.Background(), "cached")
	if cached.Err() != nil {
		t.Fatal("initial context is cancelled")
	}
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	if got := e.execContextFor(parent, "cached"); got.Err() == nil {
		t.Fatal("cancelled task runtime reused a live execution context")
	}
}
