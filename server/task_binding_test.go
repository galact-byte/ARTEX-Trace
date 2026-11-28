package server

import (
	"context"
	"testing"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
)

func TestTaskInvalidAgentBindingDoesNotBorrowAnotherModel(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	bound, err := m.pg.SaveProfile(&db.LLMProfile{Name: "invalid-bound-model", Format: "openai", Model: "bound-model"})
	if err != nil {
		t.Fatal(err)
	}
	chain, err := m.pg.SaveProfile(&db.LLMProfile{Name: "valid-chain-model", Format: "openai", Model: "chain-model", APIKey: "local-test-key"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = m.pg.SetAgentLLMProfile("worker", nil)
		_ = m.pg.DeleteProfile(bound)
		_ = m.pg.DeleteProfile(chain)
	}()
	if err := m.pg.SetAgentLLMProfile("worker", &bound); err != nil {
		t.Fatal(err)
	}
	wasEnabled, wasFallback := m.LLMPoolEnabled(), m.LLMPoolBindFallback()
	defer func() {
		_ = m.SetLLMPoolEnabled(wasEnabled)
		_ = m.SetLLMPoolBindFallback(wasFallback)
	}()
	if err := m.SetLLMPoolEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := m.SetLLMPoolBindFallback(false); err != nil {
		t.Fatal(err)
	}
	fallback := &scriptedLLMProvider{}
	s := &Server{m: m, llmOn: true, llmProv: fallback, llmCfg: agent.Config{MaxTokens: 456},
		provByProfile: map[int64]*provEntry{chain: {prov: fallback, cfg: agent.Config{MaxTokens: 123}}}}

	for _, withChain := range []bool{true, false} {
		name := "global"
		opts := db.TaskCreateOptions{}
		if withChain {
			name = "task_chain"
			opts.LLMProfileIDs = []int64{chain}
		}
		t.Run(name, func(t *testing.T) {
			task, err := m.CreateTaskWithOptions("invalid binding", "do not switch models", opts)
			if err != nil {
				t.Fatal(err)
			}
			defer m.DeleteTask(task.ID, DeleteTaskOptions{})
			runtime := &taskLLMRuntime{s: s, taskID: task.ID, agentKey: "worker"}
			if _, _, _, err := runtime.Complete(context.Background(), llm.CompletionRequest{}); err == nil {
				t.Error("invalid explicit binding must reject Complete instead of borrowing another model")
			}
			sawError := false
			for _, err := range runtime.Stream(context.Background(), llm.CompletionRequest{}) {
				sawError = sawError || err != nil
			}
			if !sawError {
				t.Error("invalid explicit binding must reject Stream instead of borrowing another model")
			}
			if s.taskRuntimeAvailable(task, "worker") {
				t.Error("a role with an unusable explicit binding must not be runnable")
			}
			if _, ok := runtime.activeCfg(); ok {
				t.Error("unusable explicit binding must not borrow another model's settings")
			}
			resolved, err := s.resolveTaskRoleLLM(task, "worker")
			if err != nil {
				t.Fatal(err)
			}
			if resolved.Available || resolved.Source != "agent_binding" || resolved.ProfileID == nil || *resolved.ProfileID != bound || resolved.Reason == "" {
				t.Errorf("resolution must identify the unusable binding: %+v", resolved)
			}
		})
	}
	if fallback.calls != 0 {
		t.Errorf("fallback model was called %d times without permission", fallback.calls)
	}
	for _, flags := range []struct {
		name             string
		pool, binding    bool
		wantFallbackUsed bool
	}{
		{"binding_switch_only", false, true, false},
		{"pool_switch_only", true, false, false},
		{"explicit_fallback", true, true, true},
	} {
		t.Run(flags.name, func(t *testing.T) {
			if err := m.SetLLMPoolEnabled(flags.pool); err != nil {
				t.Fatal(err)
			}
			if err := m.SetLLMPoolBindFallback(flags.binding); err != nil {
				t.Fatal(err)
			}
			task, err := m.CreateTaskWithOptions("binding fallback", "respect the opt-in switches", db.TaskCreateOptions{LLMProfileIDs: []int64{chain}})
			if err != nil {
				t.Fatal(err)
			}
			defer m.DeleteTask(task.ID, DeleteTaskOptions{})
			runtime := &taskLLMRuntime{s: s, taskID: task.ID, agentKey: "worker"}
			before := fallback.calls
			_, _, _, err = runtime.Complete(context.Background(), llm.CompletionRequest{})
			if (err == nil) != flags.wantFallbackUsed || (fallback.calls > before) != flags.wantFallbackUsed {
				t.Errorf("fallback opt-in not respected: err=%v calls=%d", err, fallback.calls-before)
			}
			resolved, err := s.resolveTaskRoleLLM(task, "worker")
			if err != nil || resolved.Available != flags.wantFallbackUsed {
				t.Errorf("resolution differs from execution: resolved=%+v err=%v", resolved, err)
			}
		})
	}
}
