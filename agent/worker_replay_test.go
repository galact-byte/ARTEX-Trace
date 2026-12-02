package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

// Only the paid model boundary is replayed. Worker, HTTP decoding, tools,
// PostgreSQL writes and transcript recovery use their real implementations.
type workerReplayProvider struct {
	llm.Provider
	remaining int
}

func (p *workerReplayProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	if p.remaining == 0 {
		return llm.Message{}, "", llm.Usage{}, errors.New("offline replay request budget exhausted")
	}
	p.remaining--
	return p.Provider.Complete(ctx, req)
}

func (p *workerReplayProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		yield(llm.StreamEvent{}, errors.New("offline replay requires non-streaming mode"))
	}
}

type workerReplayHook struct {
	posts  []string
	cancel context.CancelFunc
}

func (h *workerReplayHook) PreToolUse(_ context.Context, name string, _ []byte) (bool, string, []byte) {
	return name != "bench_http" && name != "report_finding" && name != "record_fact", "offline replay permits only the local probe and evidence writes", nil
}
func (h *workerReplayHook) PostToolUse(_ context.Context, name string, _, _ []byte, isErr bool) {
	if !isErr {
		h.posts = append(h.posts, name)
		if name == "report_finding" && h.cancel != nil {
			h.cancel()
		}
	}
}
func (*workerReplayHook) Stop(context.Context, []llm.Message) (bool, []string, string) {
	return false, nil, ""
}

func TestWorkerOfflineReplayEvidenceLifecycle(t *testing.T) {
	if os.Getenv("ARTEX_PG_DSN") == "" {
		t.Skip("requires explicitly configured isolated PostgreSQL; never falls back to user config")
	}
	for _, mode := range []string{"budget_resume", "cancel_after_finding", "turn_budget_settlement"} {
		t.Run(mode, func(t *testing.T) {
			dsn, _, err := db.DSN()
			if err != nil {
				t.Skip("isolated PostgreSQL required")
			}
			d, err := db.Open(dsn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = d.Close() })
			responses := make([][]byte, 2)
			for i := range responses {
				responses[i], err = os.ReadFile(filepath.Join("testdata", fmt.Sprintf("worker-replay-response-%d.json", i+1)))
				if err != nil {
					t.Fatal(err)
				}
			}
			var gatewayCalls, targetCalls atomic.Int32
			var lastRequest atomic.Value
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, readErr := io.ReadAll(r.Body)
				if readErr != nil {
					t.Error(readErr)
				}
				lastRequest.Store(string(body))
				n := gatewayCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				if n <= 2 {
					_, _ = w.Write(responses[n-1])
					return
				}
				_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Offline recovery finished; existing finding retained."},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
			}))
			defer gateway.Close()
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetCalls.Add(1)
				if r.Method != http.MethodGet || r.Header.Get("X-Bench-User") != "bench-alice" {
					http.Error(w, "synthetic identity required", http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v2/orders/1001" {
					w.WriteHeader(http.StatusForbidden)
					_, _ = io.WriteString(w, `{"error":"forbidden"}`)
					return
				}
				owner := "bench-alice"
				if r.URL.Path == "/v1/orders/1001" {
					owner = "bench-bob"
				}
				id := 1000
				if strings.HasSuffix(r.URL.Path, "/1001") {
					id = 1001
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "owner": owner, "item": "synthetic-test-order", "data_class": "synthetic-only"})
			}))
			defer target.Close()
			probeCalls := 0
			probe := writeTool("bench_http", "Read synthetic local orders only", obj(map[string]any{"paths": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}, "paths"), func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
				probeCalls++
				var args struct {
					Paths []string `json:"paths"`
				}
				if err := json.Unmarshal(in, &args); err != nil {
					return actool.Errorf("invalid paths"), nil
				}
				var observations []map[string]any
				allowed := map[string]bool{"/v1/orders/1000": true, "/v1/orders/1001": true, "/v2/orders/1000": true, "/v2/orders/1001": true}
				for _, path := range args.Paths {
					if !allowed[path] {
						return actool.Errorf("out-of-scope path"), nil
					}
					req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.URL+path, nil)
					if err != nil {
						return actool.Result{}, err
					}
					req.Header.Set("X-Bench-User", "bench-alice")
					resp, err := target.Client().Do(req)
					if err != nil {
						return actool.Result{}, err
					}
					body, err := io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					if err != nil {
						return actool.Result{}, err
					}
					observations = append(observations, map[string]any{"path": path, "actor": "bench-alice", "status": resp.StatusCode, "body": string(body)})
				}
				raw, _ := json.Marshal(observations)
				return actool.Text(string(raw)), nil
			})
			base, err := llm.NewProvider(llm.Config{Format: llm.FormatOpenAI, BaseURL: gateway.URL, APIKey: "offline-fixture-no-credential", Model: "offline-replay", MaxRetries: -1, EmptyResponseRetries: -1})
			if err != nil {
				t.Fatal(err)
			}
			provider := &workerReplayProvider{Provider: base, remaining: 2}
			maxTurns := 0
			if mode == "turn_budget_settlement" {
				maxTurns, provider.remaining = 2, 3
			}
			task, err := d.CreateTask("offline evidence lifecycle", "synthetic local HTTP only", nil, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			ts := d.Exploration(task.ExplorationID)
			iid, err := ts.AddIntent(map[string]any{"title": "offline replay", "instruction": "read local fixture and preserve evidence"}, 10, nil, "human")
			if err != nil {
				t.Fatal(err)
			}
			intent, err := ts.GetNode(iid)
			if err != nil {
				t.Fatal(err)
			}
			// Rebind the captured task-local ID without repairing the truncated JSON.
			responses[1] = []byte(strings.ReplaceAll(string(responses[1]), `\"intent_id\": 2`, fmt.Sprintf(`\"intent_id\": %d`, iid)))
			work := t.TempDir()
			worker := NewWorker(provider, "offline-replay", work, transcript.NewStore(filepath.Join(work, "transcripts")), 0, maxTurns, probe)
			worker.SetNonStreaming(func() bool { return true })
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			hook := &workerReplayHook{}
			if mode == "cancel_after_finding" {
				hook.cancel = cancel
			}
			reason, writes, runErr := worker.Execute(ctx, "worker", task.ID, nil, ts, intent, hook, nil, nil, nil)
			if probeCalls != 1 || targetCalls.Load() != 4 || writes.Findings != 1 || writes.Facts != 0 {
				t.Fatalf("unexpected effects: probes=%d GETs=%d writes=%+v", probeCalls, targetCalls.Load(), writes)
			}
			findings, err := ts.ListByKind("finding", 100)
			if err != nil || len(findings) != 1 || !strings.Contains(string(findings[0].Payload), "bench-bob") {
				t.Fatalf("saved evidence missing: findings=%v error=%v", findings, err)
			}
			for _, name := range hook.posts {
				if name == "record_fact" {
					t.Fatal("truncated tool arguments executed")
				}
			}
			switch mode {
			case "budget_resume":
				if reason != harness.ReasonModelError || runErr == nil || gatewayCalls.Load() != 2 {
					t.Fatalf("budget stop disguised as success: reason=%s error=%v calls=%d", reason, runErr, gatewayCalls.Load())
				}
				provider.remaining = 1
				reason, writes, runErr = worker.Execute(t.Context(), "worker", task.ID, nil, ts, intent, hook, nil, nil, nil)
				if reason != harness.ReasonCompleted || runErr != nil || writes.Findings != 0 || probeCalls != 1 || gatewayCalls.Load() != 3 {
					t.Fatalf("resume repeated effects or failed: reason=%s error=%v writes=%+v probes=%d calls=%d", reason, runErr, writes, probeCalls, gatewayCalls.Load())
				}
				if !strings.Contains(lastRequest.Load().(string), "bench-bob") || !strings.Contains(lastRequest.Load().(string), "report_finding") {
					t.Fatal("resume lost saved conversation evidence")
				}
			case "cancel_after_finding":
				if reason == harness.ReasonCompleted || runErr == nil || ctx.Err() == nil {
					t.Fatalf("cancellation disguised as success: reason=%s error=%v", reason, runErr)
				}
			case "turn_budget_settlement":
				if reason != harness.ReasonMaxTurns || runErr != nil || gatewayCalls.Load() != 3 {
					t.Fatalf("turn budget did not settle: reason=%s error=%v calls=%d", reason, runErr, gatewayCalls.Load())
				}
			}
			findings, err = ts.ListByKind("finding", 100)
			if err != nil || len(findings) != 1 {
				t.Fatalf("evidence duplicated or lost: findings=%d error=%v", len(findings), err)
			}
			t.Logf("mode=%s terminal=%s saved_findings=1 truncated_fact_writes=0 GETs=%d external_model_calls=0", mode, reason, targetCalls.Load())
		})
	}
}
