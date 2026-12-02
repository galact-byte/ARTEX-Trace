package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

type controlledSettlementHook struct {
	controlledHook
	cancel context.CancelFunc
}

func (h *controlledSettlementHook) PostToolUse(ctx context.Context, name string, input, result []byte, isErr bool) {
	h.controlledHook.PostToolUse(ctx, name, input, result, isErr)
	if name == "report_finding" && !isErr && h.cancel != nil {
		h.cancel()
	}
}

// A late SDK budget or an oversized settlement phase must not consume the
// gateway's eight-call allowance before evidence is written. Only the external
// model is scripted; the shared comparison configuration and writes are real.
func TestControlledComparisonOfflineSettlement(t *testing.T) {
	if os.Getenv("ARTEX_PG_DSN") == "" {
		t.Skip("requires explicitly configured isolated PostgreSQL")
	}
	for _, mode := range []string{"report_then_summary", "settlement_turn_cap", "error_before_write", "error_after_write", "cancel_after_write", "malformed_write"} {
		t.Run(mode, func(t *testing.T) {
			dsn, _, err := db.DSN()
			if err != nil {
				t.Fatal(err)
			}
			d, err := db.Open(dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			task, err := d.CreateTask("offline controlled settlement", "synthetic local evidence only", nil, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			ts := d.Exploration(task.ExplorationID)
			iid, err := ts.AddIntent(map[string]any{"title": "settlement replay", "instruction": "Read synthetic service configuration; report only the observed exposure."}, 10, nil, "human")
			if err != nil {
				t.Fatal(err)
			}
			intent, err := ts.GetNode(iid)
			if err != nil {
				t.Fatal(err)
			}

			var calls, gets, settlementCalls atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gets.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"service_token":"synthetic-settlement-token","data_class":"synthetic-only"}`)
			}))
			defer target.Close()
			probe := writeTool("bench_request", "Read the synthetic loopback fixture", obj(map[string]any{}), func(ctx context.Context, _ json.RawMessage) (actool.Result, error) {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.URL, nil)
				if err != nil {
					return actool.Result{}, err
				}
				resp, err := target.Client().Do(req)
				if err != nil {
					return actool.Result{}, err
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				if err != nil {
					return actool.Result{}, err
				}
				return actool.Text(string(body)), nil
			})
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				// Mirror the already-approved per-group gateway cap, independently of
				// the worker/provider configuration under test. No external forwarding.
				if n > 8 {
					http.Error(w, "offline gateway budget exhausted", http.StatusTooManyRequests)
					return
				}
				var request struct {
					Messages []struct {
						Role    string `json:"role"`
						Content any    `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					http.Error(w, "invalid request", 400)
					return
				}
				settling := false
				for _, message := range request.Messages {
					if message.Role == "user" && strings.Contains(fmt.Sprint(message.Content), WrapupDefault("worker")) {
						settling = true
					}
				}
				name, arguments, text := "bench_request", "{}", ""
				if settling {
					s := settlementCalls.Add(1)
					if (mode == "error_before_write" && s == 1) || (mode == "error_after_write" && s == 2) {
						http.Error(w, "injected offline provider failure", http.StatusServiceUnavailable)
						return
					}
					if s == 1 {
						name = "report_finding"
						data, _ := json.Marshal(map[string]any{"intent_id": iid, "vulnclass": "Synthetic configuration exposure", "severity": "medium", "summary": "Synthetic service token readable without authentication", "evidence": "Loopback GET returned service_token=synthetic-settlement-token", "detail": "Synthetic-only fixture; not a real system vulnerability."})
						arguments = string(data)
						if mode == "malformed_write" {
							arguments = `{"intent_id":`
						}
					} else if mode == "settlement_turn_cap" {
						name = "record_fact"
						data, _ := json.Marshal(map[string]any{"intent_id": iid, "summary": "Synthetic evidence checkpoint", "detail": "Do not probe during settlement."})
						arguments = string(data)
					} else {
						name, text = "", "Offline settlement finished; no external model was called."
					}
				}
				message := map[string]any{"role": "assistant", "content": text}
				finish := "stop"
				if name != "" {
					finish = "tool_calls"
					message["tool_calls"] = []any{map[string]any{"id": fmt.Sprintf("offline-%d", n), "type": "function", "function": map[string]any{"name": name, "arguments": arguments}}}
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"id": fmt.Sprintf("offline-%d", n), "object": "chat.completion", "model": "deepseek-flash", "choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finish}}, "usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}})
			}))
			defer gateway.Close()
			base, err := llm.NewProvider(llm.Config{Format: llm.FormatOpenAI, BaseURL: gateway.URL, APIKey: "offline-no-credential", Model: "deepseek-flash", MaxRetries: -1, EmptyResponseRetries: -1})
			if err != nil {
				t.Fatal(err)
			}
			worker, bounded := newControlledComparisonWorker(t, base, t.TempDir(), probe)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			hook := &controlledSettlementHook{}
			if mode == "cancel_after_write" {
				hook.cancel = cancel
			}
			reason, writes, runErr := worker.Execute(ctx, "worker", task.ID, nil, ts, intent, hook, nil, nil, nil)
			findings, err := ts.ListByKind("finding", 100)
			if err != nil {
				t.Fatal(err)
			}
			wantFindings, wantCalls := 1, int32(8)
			wantReason, wantErr := harness.ReasonMaxTurns, false
			switch mode {
			case "error_before_write":
				wantFindings, wantCalls, wantReason, wantErr = 0, 7, harness.ReasonModelError, true
			case "error_after_write":
				wantReason, wantErr = harness.ReasonModelError, true
			case "cancel_after_write":
				wantCalls, wantReason, wantErr = 7, harness.ReasonAbortedTools, true
			case "malformed_write":
				wantFindings = 0
			}
			if calls.Load() != wantCalls || bounded.calls != int(wantCalls) || gets.Load() != 6 || reason != wantReason || (runErr != nil) != wantErr || len(findings) != wantFindings || writes.Findings != wantFindings {
				t.Fatalf("settlement contract: calls=%d provider_calls=%d GETs=%d settlement_calls=%d reason=%s err=%v findings=%d writes=%+v; want calls=%d GETs=6 reason=%s error=%v findings=%d", calls.Load(), bounded.calls, gets.Load(), settlementCalls.Load(), reason, runErr, len(findings), writes, wantCalls, wantReason, wantErr, wantFindings)
			}
			if wantFindings == 1 && !strings.Contains(string(findings[0].Payload), "synthetic-settlement-token") {
				t.Fatal("saved finding lost the observed evidence")
			}
			if mode == "settlement_turn_cap" && writes.Facts != 1 {
				t.Fatalf("settlement did not stop after its second tool turn: writes=%+v", writes)
			}
			t.Logf("mode=%s calls=%d GETs=%d settlement_calls=%d reason=%s findings=%d external_model_calls=0", mode, calls.Load(), gets.Load(), settlementCalls.Load(), reason, len(findings))
		})
	}
}
