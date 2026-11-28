package server

import (
	"context"
	"testing"
	"time"
)

func TestManagerCloseDrainsServerBeforeClosingDatabase(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatalf("test database is required: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	s := New(ctx, m, dir, dir, dir)
	rt := s.engine.registerTaskRoutines(s.ctx, "shutdown-sentinel", 1)
	started := make(chan struct{})
	workerDone := make(chan error, 1)
	runTaskRoutine(rt, func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		_, err := m.pg.Exec("SELECT 1")
		workerDone <- err
	})
	<-started
	closed := make(chan error, 1)
	go func() { closed <- m.Close() }()
	select {
	case <-s.ctx.Done():
	case <-time.After(2 * time.Second):
		cancel()
		<-closed
		t.Fatal("manager close did not cancel its server")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("manager close did not finish after cancelling workers")
	}
	select {
	case err := <-workerDone:
		if err != nil {
			t.Fatalf("database closed before the worker finished: %v", err)
		}
	default:
		t.Fatal("manager close returned while a worker was still running")
	}
	if err := m.Close(); err != nil {
		t.Fatalf("repeated close: %v", err)
	}
}
