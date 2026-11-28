package server

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/tool"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/internal/tasktiming"
	"github.com/Autumn-27/norma/llm"
)

func TestEngineTimingOwnsToolRunAndPauseBoundaries(t *testing.T) {
	isolateWakeTestTools(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	task, err := m.CreateTask("engine timing", "local fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := task.Store.AddIntent(map[string]any{"summary": "timed local work"}, 5, nil, "human"); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(m)
	defer e.shutdown()
	entered := make(chan struct{})
	var once sync.Once
	agent.ToolAugment = func(context.Context, string) ([]tool.CoreTool, agent.DeferredInfo, func()) {
		probe := tool.Build(tool.Spec{Name: "TimingProbe", Schema: map[string]any{"type": "object"}, Run: func(ctx context.Context, _ json.RawMessage, _ *tool.ToolContext) (tool.Result, error) {
			once.Do(func() { close(entered) })
			<-ctx.Done()
			return tool.Result{}, ctx.Err()
		}})
		return []tool.CoreTool{probe}, agent.DeferredInfo{}, func() {}
	}
	provider := retestProvider{complete: func(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "timed-tool", Name: "TimingProbe", Input: json.RawMessage(`{}`)}}}, "tool_use", llm.Usage{}, nil
	}}
	worker := agent.NewWorker(llmrec.Wrap(provider, m.pg, "fixture", "", "", "", func() bool { return false }), "fixture", m.dir, nil, 10000, 2)
	worker.SetNonStreaming(func() bool { return true })
	e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) { return nil, worker })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); e.workerLoop(ctx, task, "worker-1") }()
	defer func() { cancel(); <-done }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("engine never executed probe")
	}
	time.Sleep(25 * time.Millisecond)
	e.Pause(task.ID, agent.AbortWorkPausedByUser)
	deadline := time.Now().Add(3 * time.Second)
	for e.inflightCount(task.ID) > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	stats, err := m.pg.TaskTiming(id)
	if err != nil {
		t.Fatal(err)
	}
	if stats.ActiveMs < 20 || stats.ByKindMs["tool"] < 20 || stats.CumulativeMs["model"] < 0 || stats.Unfinished != 0 {
		t.Fatalf("missing engine timing boundaries: %+v", stats)
	}
	var models int
	if err := m.pg.QueryRow(`SELECT count(*) FROM task_timing_spans WHERE task_id=$1 AND kind='model'`, id).Scan(&models); err != nil || models != 1 {
		t.Fatalf("model timing rows=%d err=%v", models, err)
	}
	time.Sleep(100 * time.Millisecond)
	after, err := m.pg.TaskTiming(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.ActiveMs != stats.ActiveMs || after.ObservedMs != stats.ObservedMs {
		t.Fatalf("pause time was recorded: before=%+v after=%+v", stats, after)
	}
}

func TestTaskTimingRecordsRetryBackoff(t *testing.T) {
	for _, mode := range []string{"complete", "stream"} {
		t.Run(mode, func(t *testing.T) {
			m, err := NewManager(t.TempDir(), "")
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			task, err := m.CreateTask("timed retry", "fixture", nil, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			previous := sameProviderRetryBackoff
			sameProviderRetryBackoff = func(int) time.Duration { return 20 * time.Millisecond }
			defer func() { sameProviderRetryBackoff = previous }()
			calls := 0
			provider := retestProvider{complete: func(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
				calls++
				if calls == 1 {
					return llm.Message{}, "", llm.Usage{}, errors.New("anthropic: overloaded_error")
				}
				return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("ok")}}, "stop", llm.Usage{}, nil
			}}
			hooks := taskLLMStreamHooks{current: func() (taskLLMSelection, error) { return taskLLMSelection{provider: provider}, nil }}
			streamProvider := &flakyThenOKProvider{failCount: 1, failErr: errors.New("anthropic: overloaded_error"), okEvents: []llm.StreamEvent{{Type: llm.SETextDelta, Text: "ok"}}}
			if mode == "stream" {
				hooks.current = func() (taskLLMSelection, error) { return taskLLMSelection{provider: streamProvider}, nil }
			}
			ctx := tasktiming.WithTask(t.Context(), m.pg, task.ID)
			if mode == "complete" {
				_, _, _, err = completeTaskLLM(ctx, task.ID, llm.CompletionRequest{}, hooks)
			} else {
				_, err = collectTaskLLMStream(streamTaskLLM(ctx, task.ID, llm.CompletionRequest{}, hooks))
				calls = streamProvider.calls
			}
			if err != nil || calls != 2 {
				t.Fatalf("retry result: calls=%d err=%v", calls, err)
			}
			id, _ := strconv.ParseInt(task.ID, 10, 64)
			stats, err := m.pg.TaskTiming(id)
			if err != nil {
				t.Fatal(err)
			}
			if stats.ByKindMs["backoff"] < 15 || stats.Unfinished != 0 {
				t.Fatalf("retry wait unobserved: %+v", stats)
			}
		})
	}
}
