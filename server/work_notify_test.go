package server

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestWorkNotificationBroadcastsToAllIdleWorkers(t *testing.T) {
	var ready workNotifier
	wake := ready.snapshot()
	const workers = 3
	var wg sync.WaitGroup
	wg.Add(workers)
	results := make(chan bool, workers)
	for range workers {
		go func() {
			defer wg.Done()
			results <- waitForWork(context.Background(), wake, time.Second)
		}()
	}
	ready.signal()
	wg.Wait()
	close(results)
	for cancelled := range results {
		if cancelled {
			t.Fatal("notification reported cancellation")
		}
	}
	select {
	case <-ready.snapshot():
		t.Fatal("new generation remained signalled and would spin")
	default:
	}
}

func TestWorkNotificationBetweenClaimAndWaitIsNotLost(t *testing.T) {
	var ready workNotifier
	wake := ready.snapshot()
	ready.signal()
	start := time.Now()
	if waitForWork(context.Background(), wake, time.Second) {
		t.Fatal("notification reported cancellation")
	}
	if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
		t.Fatalf("notification waited for polling fallback: %v", elapsed)
	}
}

func TestWorkWaitCancellationWinsOverReadyNotification(t *testing.T) {
	var ready workNotifier
	wake := ready.snapshot()
	ready.signal()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 100 {
		if !waitForWork(ctx, wake, time.Second) {
			t.Fatal("cancelled worker accepted work notification")
		}
	}
}

func TestWorkWaitKeepsPollingFallback(t *testing.T) {
	var ready workNotifier
	start := time.Now()
	if waitForWork(context.Background(), ready.snapshot(), 20*time.Millisecond) {
		t.Fatal("fallback reported cancellation")
	}
	if time.Since(start) < 20*time.Millisecond {
		t.Fatal("worker would busy-loop without notifications")
	}
}

func TestWorkWaitCancellationInterruptsIdleWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var ready workNotifier
	result := make(chan bool, 1)
	go func() { result <- waitForWork(ctx, ready.snapshot(), time.Minute) }()
	cancel()
	select {
	case cancelled := <-result:
		if !cancelled {
			t.Fatal("cancellation not reported")
		}
	case <-time.After(time.Second):
		t.Fatal("idle worker did not stop")
	}
}
