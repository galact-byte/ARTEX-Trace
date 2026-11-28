package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/norma/llm"
)

func isolateWakeTestTools(t *testing.T) {
	t.Helper()
	oldAugment, oldResolve, oldPrompt := agent.ToolAugment, agent.ToolResolve, agent.PromptOverride
	agent.ToolAugment, agent.ToolResolve, agent.PromptOverride = nil, nil, nil
	t.Cleanup(func() {
		agent.ToolAugment, agent.ToolResolve, agent.PromptOverride = oldAugment, oldResolve, oldPrompt
	})
}

func TestWorkerWakeLifecycle(t *testing.T) {
	for _, mode := range []string{"broadcast", "paused", "fallback"} {
		t.Run(mode, func(t *testing.T) {
			isolateWakeTestTools(t)
			m, err := NewManager(t.TempDir(), "")
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			task, err := m.CreateTask("wake lifecycle", "local fixture", nil, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			e := NewEngine(m)
			defer e.shutdown()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			called := make(chan struct{}, 10)
			worker := agent.NewWorker(retestProvider{complete: func(ctx context.Context, _ llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
				called <- struct{}{}
				<-ctx.Done()
				return llm.Message{}, "", llm.Usage{}, ctx.Err()
			}}, "fixture", m.dir, nil, 10000, 1)
			worker.SetNonStreaming(func() bool { return true })
			entered := make(chan struct{}, 10)
			e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) {
				select {
				case entered <- struct{}{}:
				default:
				}
				return nil, worker
			})
			if mode == "paused" {
				e.Pause(task.ID, agent.AbortWorkPausedByUser)
			}
			count := 1
			if mode == "broadcast" {
				count = 3
			}
			var wg sync.WaitGroup
			for i := 0; i < count; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					e.workerLoop(ctx, task, fmt.Sprintf("worker-%d", i))
				}(i)
			}
			defer func() { cancel(); wg.Wait() }()
			for i := 0; i < count; i++ {
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("worker did not enter loop")
				}
			}
			time.Sleep(100 * time.Millisecond)
			for i := 0; i < count; i++ {
				if _, err := task.Store.AddIntent(map[string]any{"summary": fmt.Sprintf("fixture-%d", i)}, 5, nil, "human"); err != nil {
					t.Fatal(err)
				}
			}
			start := time.Now()
			if mode != "fallback" {
				task.Notify()
			}
			if mode == "paused" {
				select {
				case <-called:
					t.Fatal("paused worker claimed work after notification")
				case <-time.After(150 * time.Millisecond):
				}
				intents, err := task.Store.CountOpenIntents()
				if err != nil || intents != 1 {
					t.Fatalf("paused frontier changed: %d intents, %v", intents, err)
				}
				e.Resume(task)
			}
			limit := 500 * time.Millisecond
			if mode != "broadcast" {
				limit = 2 * time.Second
			}
			deadline := time.NewTimer(limit)
			defer deadline.Stop()
			for i := 0; i < count; i++ {
				select {
				case <-called:
				case <-deadline.C:
					t.Fatalf("only %d/%d workers reached provider", i, count)
				}
			}
			t.Logf("%s: %d workers reached provider in %v", mode, count, time.Since(start))
		})
	}
}

func TestPlannerDispatchWakesIdleWorkerBeforeRoundEnds(t *testing.T) {
	isolateWakeTestTools(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	task, err := m.CreateTask("planner wake", "local fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := task.Store.AddGoal(map[string]any{"text": "local fixture"}, "human"); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(m)
	e.debounce = time.Millisecond
	defer e.shutdown()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := make(chan struct{}, 10)
	worker := agent.NewWorker(retestProvider{complete: func(ctx context.Context, _ llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		called <- struct{}{}
		<-ctx.Done()
		return llm.Message{}, "", llm.Usage{}, ctx.Err()
	}}, "fixture", m.dir, nil, 10000, 1)
	worker.SetNonStreaming(func() bool { return true })
	planning := make(chan struct{})
	var once sync.Once
	planner := agent.NewPlanner(retestProvider{complete: func(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		for _, msg := range req.Messages {
			for _, block := range msg.Content {
				if block.Type == llm.BlockToolResult && block.ToolUseID == "new-work" {
					once.Do(func() { close(planning) })
					<-ctx.Done()
					return llm.Message{}, "", llm.Usage{}, ctx.Err()
				}
			}
		}
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "new-work", Name: "add_intent", Input: json.RawMessage(`{"summary":"planner-dispatched local fixture"}`)}}}, "tool_use", llm.Usage{}, nil
	}}, "fixture", m.dir, nil, 10000, 0)
	planner.SetNonStreaming(func() bool { return true })
	entered := make(chan struct{}, 10)
	e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) {
		select {
		case entered <- struct{}{}:
		default:
		}
		return planner, worker
	})
	done := make(chan struct{})
	go func() { defer close(done); e.workerLoop(ctx, task, "worker-1") }()
	plannerDone := make(chan struct{})
	go func() { defer close(plannerDone); e.plannerLoop(ctx, task) }()
	defer func() { cancel(); <-done; <-plannerDone }()
	<-entered
	time.Sleep(100 * time.Millisecond)
	// Wake only the planner: worker notification must come from successful dispatch.
	task.notify <- struct{}{}
	select {
	case <-planning:
	case <-time.After(5 * time.Second):
		t.Fatal("planner did not finish add_intent")
	}
	start := time.Now()
	select {
	case <-called:
		t.Logf("planner dispatch reached worker while round remains active in %v", time.Since(start))
	case <-time.After(500 * time.Millisecond):
		t.Fatal("persisted planner work waited for polling while planning continued")
	}
}
func TestIdleWorkerClaimsNewWorkOnTaskNotification(t *testing.T) {
	isolateWakeTestTools(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	task, err := m.CreateTask("idle wake", "local fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(m)
	defer e.shutdown()
	called := make(chan struct{}, 10)
	worker := agent.NewWorker(retestProvider{complete: func(_ context.Context, _ llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		called <- struct{}{}
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("local fixture finished")}}, "end_turn", llm.Usage{}, nil
	}}, "fixture", m.dir, nil, 10000, 1)
	worker.SetNonStreaming(func() bool { return true })
	entered := make(chan struct{}, 10)
	e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) {
		entered <- struct{}{}
		return nil, worker
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); e.workerLoop(ctx, task, "worker-1") }()
	defer func() { cancel(); <-done }()
	<-entered
	// Allow the initial empty claim to finish, placing the real loop in idle wait.
	time.Sleep(100 * time.Millisecond)
	if _, err := task.Store.AddIntent(map[string]any{"summary": "local-only wake fixture"}, 5, nil, "human"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	task.Notify()
	select {
	case <-called:
		t.Logf("new intent reached provider in %v", time.Since(start))
	case <-time.After(500 * time.Millisecond):
		t.Fatal("new intent waited for 800ms idle polling instead of notification")
	}
}
