package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/assessment"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

type assessmentHook struct {
	pre, post int
	block     bool
	result    string
}

func (h *assessmentHook) PreToolUse(_ context.Context, _ string, _ []byte) (bool, string, []byte) {
	h.pre++
	return h.block, "test refusal", nil
}
func (h *assessmentHook) PostToolUse(_ context.Context, _ string, _, result []byte, _ bool) {
	h.post++
	h.result = string(result)
}
func (h *assessmentHook) Stop(context.Context, []llm.Message) (bool, []string, string) {
	return false, nil, ""
}

type assessmentFinalProvider struct {
	calls    int
	messages []llm.Message
}

func (p *assessmentFinalProvider) Complete(_ context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.calls++
	p.messages = req.Messages
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("fixture review; no finding claimed")}}, "end_turn", llm.Usage{}, nil
}
func (p *assessmentFinalProvider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		p.calls++
		p.messages = req.Messages
		for _, ev := range []llm.StreamEvent{{Type: llm.SEMessageStart}, {Type: llm.SETextDelta, Text: "fixture review; no finding claimed"}, {Type: llm.SEMessageDelta, StopReason: "end_turn"}, {Type: llm.SEMessageStop}} {
			if !yield(ev, nil) {
				return
			}
		}
	}
}

func TestAssessmentBootstrapWorkerUsesPersistedPlanAndResumesWithoutRepeating(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skip("no isolated database configured")
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream_%v", streaming), func(t *testing.T) {
			project := t.TempDir()
			for name, body := range map[string]string{"project.config.json": `{"appid":"wx0123456789abcdef"}`, "app.json": `{"pages":["pages/index/index"]}`} {
				if err := os.WriteFile(filepath.Join(project, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			task, err := d.CreateTaskWithOptions("bootstrap integration fixture", "only local source inspection", db.TaskCreateOptions{Assessment: &assessment.Input{Kind: "miniapp", Target: project}})
			if err != nil {
				t.Fatal(err)
			}
			ts := d.Exploration(task.ExplorationID)
			nodes, err := ts.ListByKind("intent", 100)
			if err != nil {
				t.Fatal(err)
			}
			var intent *db.Node
			for _, n := range nodes {
				if strings.Contains(string(n.Payload), `"assessment_check_id": "source"`) || strings.Contains(string(n.Payload), `"assessment_check_id":"source"`) {
					intent = n
				}
			}
			if intent == nil {
				t.Fatal("persisted source invocation absent")
			}
			base := &assessmentFinalProvider{}
			hook := &assessmentHook{}
			work := t.TempDir()
			worker := NewWorker(base, "fixture", work, transcript.NewStore(filepath.Join(work, "transcripts")), 0, 4)
			worker.SetNonStreaming(func() bool { return !streaming })
			emit := func(a db.Activity) {
				if _, err := ts.AppendActivity(a); err != nil {
					t.Error(err)
				}
			}
			if _, _, err := worker.Execute(t.Context(), "worker", task.ID, nil, ts, intent, hook, emit, nil, nil); err != nil {
				t.Fatal(err)
			}
			if hook.pre != 1 || hook.post != 1 || !strings.Contains(hook.result, "wx0123456789abcdef") {
				t.Fatalf("worker did not execute saved source call: %+v", hook)
			}
			result, err := d.TaskAssessment(task.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, check := range result.Checks {
				if check.ID == "source" && (check.ToolResults != 1 || check.ToolErrors != 0) {
					t.Fatalf("source evidence missing: %+v", check)
				}
				if check.ID != "source" && check.ToolResults != 0 {
					t.Fatalf("source evidence leaked: %+v", check)
				}
			}
			if _, _, err := worker.Execute(t.Context(), "worker", task.ID, nil, ts, intent, hook, emit, nil, nil); err != nil {
				t.Fatal(err)
			}
			if hook.pre != 1 {
				t.Fatal("resumed worker repeats initial source operation")
			}
		})
	}
}

func TestAssessmentBootstrapKeepsDeferredToolVisibilityGate(t *testing.T) {
	for _, unlocked := range []bool{false, true} {
		t.Run(fmt.Sprintf("unlocked_%v", unlocked), func(t *testing.T) {
			executions := 0
			name := "mcp__fixture__inspect_web_flow"
			native := actool.Build(actool.Spec{Name: name, Schema: map[string]any{"type": "object"}, Run: func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
				executions++
				return actool.Text("fixture boundary; no external connection"), nil
			}})
			payload, _ := json.Marshal(map[string]any{"assessment_check_id": "entry", "assessment_call": map[string]any{"tool": "inspect_web_flow", "arguments": map[string]any{"base_url": "http://127.0.0.1"}}})
			unlock := actool.NewUnlockSet()
			if unlocked {
				unlock = actool.NewUnlockSet(name)
			}
			s := agentcore.NewSession(agentcore.Options{Provider: assessmentProvider(&assessmentFinalProvider{}, &db.Node{ID: 88, Payload: payload}, native), Tools: []actool.CoreTool{native}, DeferredTools: []string{name}, UnlockSet: unlock, NonStreaming: true, PermissionMode: permission.ModeBypass, MaxTurns: 4, WorkingDir: t.TempDir()})
			defer s.Close()
			if _, _, err := captureRunSession(t.Context(), s, "start", nil); err != nil {
				t.Fatal(err)
			}
			want := 0
			if unlocked {
				want = 1
			}
			if executions != want {
				t.Fatalf("deferred gate: executed=%d want=%d", executions, want)
			}
		})
	}
}

func TestAssessmentBootstrapRunsRealSourceThroughExistingHarnessAndGuard(t *testing.T) {
	for _, streaming := range []bool{true, false} {
		for _, blocked := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream_%v_block_%v", streaming, blocked), func(t *testing.T) {
				tool, _ := miniappFixture(t)
				project := t.TempDir()
				for name, body := range map[string]string{"project.config.json": `{"appid":"wx0123456789abcdef"}`, "app.json": `{"pages":["pages/index/index"]}`} {
					if err := os.WriteFile(filepath.Join(project, name), []byte(body), 0600); err != nil {
						t.Fatal(err)
					}
				}
				payload, _ := json.Marshal(map[string]any{"assessment_check_id": "source", "assessment_call": map[string]any{"tool": "inspect_miniapp", "arguments": map[string]any{"mode": "source", "project_dir": project}}})
				base := &assessmentFinalProvider{}
				hook := &assessmentHook{block: blocked}
				s := agentcore.NewSession(agentcore.Options{Provider: assessmentProvider(base, &db.Node{ID: 71, Payload: payload}), Tools: []actool.CoreTool{tool}, PermissionMode: permission.ModeBypass, Hooks: hook, WorkingDir: t.TempDir(), NonStreaming: !streaming, MaxTurns: 4})
				defer s.Close()
				var activities []db.Activity
				if _, _, err := captureRunSession(context.Background(), s, "start task", func(a db.Activity) { activities = append(activities, a) }); err != nil {
					t.Fatal(err)
				}
				if hook.pre != 1 {
					t.Fatalf("planned native call never entered the existing guard: %+v; model=%d messages=%+v activity=%+v", hook, base.calls, base.messages, activities)
				}
				if !blocked && (hook.post != 1 || !strings.Contains(hook.result, "wx0123456789abcdef")) {
					t.Fatalf("real source result absent: %+v", hook)
				}
				if blocked && hook.post != 0 {
					t.Fatal("native execution bypassed the guard")
				}
				if base.calls != 1 || len(base.messages) < 3 {
					t.Fatal("model did not receive actual native result for review")
				}
				found := false
				for _, a := range activities {
					if a.Kind == "tool_result" {
						found = true
					}
				}
				if !found {
					t.Fatal("native call bypassed normal activity recording")
				}
				if _, _, err := captureRunSession(context.Background(), s, "continue", nil); err != nil {
					t.Fatal(err)
				}
				if hook.pre != 1 {
					t.Fatal("continuation repeats the initial device/source operation")
				}
			})
		}
	}
}
