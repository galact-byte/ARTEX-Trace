package server

import (
	"context"
	"fmt"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/harness"
)

func TestBudgetTaskIdentityReachesNestedTools(t *testing.T) {
	e := NewEngine(nil)
	ctx := e.execContextFor(t.Context(), "42")
	defer e.StopTask("42")
	if got := llmrec.TaskIDFrom(ctx); got != "42" {
		t.Fatalf("nested approval/compaction calls lost budget task id: %q", got)
	}
}

func TestBudgetStopIsNotRetriedAsProviderFailure(t *testing.T) {
	err := fmt.Errorf("wrapped: %w", db.ErrBudgetExceeded)
	if isRetryableStreamError(err) {
		t.Fatal("task budget exhaustion must not retry the provider")
	}
	if retryableWorkerModelError(harness.ReasonModelError, err) {
		t.Fatal("task budget exhaustion must not replay the whole intent")
	}
}
func TestBudgetStopPausesTaskWithAudit(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	s := New(ctx, m, dir, dir, dir)
	defer cancel()
	// Create after runtime restoration: this unit test drives the budget stop
	// directly, without racing planner completion of an empty startup task.
	task, err := m.CreateTask("预算暂停", "本地测试", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer m.pg.DeleteTask(mustTaskInt(t, task.ID))
	defer s.engine.StopTask(task.ID)
	s.handleBudgetStop(task.ID, fmt.Errorf("wrapped: %w", db.ErrBudgetExceeded))
	if !task.lifecycleSnapshot().Paused || !s.engine.IsPaused(task.ID) {
		t.Fatal("budget exhaustion did not persistently pause task")
	}
	saved, err := m.pg.GetTask(mustTaskInt(t, task.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Paused {
		t.Fatal("pause lost on restart")
	}
}
