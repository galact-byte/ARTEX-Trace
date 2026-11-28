package server

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/norma/llm"
)

// A polling tick must not create a new interval, and pause must split the wait.
func TestIdleTimingCoalescesPollingAndExcludesPause(t *testing.T) {
	isolateWakeTestTools(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	task, err := m.CreateTask("idle timing", "local fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(m)
	defer e.shutdown()
	worker := agent.NewWorker(retestProvider{complete: func(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		t.Error("idle worker called model")
		return llm.Message{}, "end_turn", llm.Usage{}, nil
	}}, "fixture", m.dir, nil, 10000, 1)
	e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) { return nil, worker })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); e.workerLoop(ctx, task, "idle") }()
	defer func() { cancel(); <-done }()
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	time.Sleep(1750 * time.Millisecond)
	var rows, open int
	err = m.pg.QueryRow(`SELECT count(*),count(*) FILTER (WHERE ended_at IS NULL) FROM task_timing_spans WHERE task_id=$1 AND kind='scheduler'`, id).Scan(&rows, &open)
	if err != nil || rows != 1 || open != 1 {
		t.Fatalf("idle polling not coalesced: rows=%d open=%d err=%v", rows, open, err)
	}
	e.Pause(task.ID, agent.AbortWorkPausedByUser)
	deadline := time.Now().Add(2 * time.Second)
	for e.inflightCount(task.ID) > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	before, err := m.pg.TaskTiming(id)
	if err != nil {
		t.Fatal(err)
	}
	if before.Unfinished != 0 || before.ByKindMs["scheduler"] < 1500 {
		t.Fatalf("pause did not close idle wait: %+v", before)
	}
	time.Sleep(150 * time.Millisecond)
	after, err := m.pg.TaskTiming(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.ActiveMs != before.ActiveMs || after.ObservedMs != before.ObservedMs {
		t.Fatalf("pause counted as idle wait: before=%+v after=%+v", before, after)
	}
	e.Resume(task)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err = m.pg.QueryRow(`SELECT count(*) FROM task_timing_spans WHERE task_id=$1 AND kind='scheduler'`, id).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if rows != 2 {
		t.Fatalf("resume did not start a fresh idle wait: rows=%d", rows)
	}
	cancel()
	<-done
	final, err := m.pg.TaskTiming(id)
	if err != nil {
		t.Fatal(err)
	}
	if final.Unfinished != 0 {
		t.Fatalf("cancel left timing rows open: %+v", final)
	}
}

func TestIdleTimingDrainsBeforeDeleteOrSettle(t *testing.T) {
	for _, action := range []string{"delete", "settle"} {
		t.Run(action, func(t *testing.T) {
			isolateWakeTestTools(t)
			m, err := NewManager(t.TempDir(), "")
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			task, err := m.CreateTask("idle drain", "local fixture", nil, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			e := NewEngine(m)
			defer e.shutdown()
			worker := agent.NewWorker(retestProvider{}, "fixture", m.dir, nil, 10000, 1)
			e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) { return nil, worker })
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() { defer close(done); e.workerLoop(ctx, task, "idle") }()
			defer func() { cancel(); <-done }()
			id, _ := strconv.ParseInt(task.ID, 10, 64)
			deadline := time.Now().Add(3 * time.Second)
			var open int
			for time.Now().Before(deadline) {
				if err := m.pg.QueryRow(`SELECT count(*) FROM task_timing_spans WHERE task_id=$1 AND kind='scheduler' AND ended_at IS NULL`, id).Scan(&open); err != nil {
					t.Fatal(err)
				}
				if open == 1 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if open != 1 {
				t.Fatal("worker did not start idle interval")
			}
			if action == "delete" {
				if !e.BeginDelete(task.ID) {
					t.Fatal("delete barrier not installed")
				}
			} else if !e.markSettling(task.ID) {
				t.Fatal("settle barrier not installed")
			}
			deadline = time.Now().Add(2 * time.Second)
			for e.inflightCount(task.ID) > 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if e.inflightCount(task.ID) != 0 {
				t.Fatal("idle timing blocked quiescence")
			}
			stats, err := m.pg.TaskTiming(id)
			if err != nil || stats.Unfinished != 0 {
				t.Fatalf("drain preceded timing write: %+v err=%v", stats, err)
			}
			if action == "delete" {
				if err := m.pg.DeleteTask(id); err != nil {
					t.Fatal(err)
				}
				time.Sleep(50 * time.Millisecond)
				var rows int
				if err := m.pg.QueryRow(`SELECT count(*) FROM task_timing_spans WHERE task_id=$1`, id).Scan(&rows); err != nil || rows != 0 {
					t.Fatalf("post-delete timing rows=%d err=%v", rows, err)
				}
			}
		})
	}
}
