package llmrec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
)

func recorderBudgetFixture(t *testing.T, handler http.HandlerFunc) (*db.DB, int64, *Recorder) {
	t.Helper()
	dsn := os.Getenv("ARTEX_PG_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL required")
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.EnsureLLMUsageTable(); err != nil {
		pg.Close()
		t.Fatal(err)
	}
	task, err := pg.CreateTask("budget recorder", "local fixture", nil, 0, 0)
	if err != nil {
		pg.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteTask(task.ID); _ = pg.Close() })
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	provider, err := llm.NewProvider(llm.Config{Format: llm.FormatOpenAI, BaseURL: srv.URL, APIKey: "fixture", Model: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	return pg, task.ID, Wrap(provider, pg, "fixture", "budget-fixture", "", "", func() bool { return false })
}
func TestBudgetRejectsCompleteAndStreamBeforeHTTP(t *testing.T) {
	var calls atomic.Int64
	pg, id, r := recorderBudgetFixture(t, func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); http.Error(w, "must not call", 500) })
	if err := pg.SetTokenBudget(id, 1); err != nil {
		t.Fatal(err)
	}
	ctx := WithTaskID(context.Background(), strconv.FormatInt(id, 10))
	_, _, _, err := r.Complete(ctx, llm.CompletionRequest{})
	if !errors.Is(err, db.ErrBudgetExceeded) {
		t.Fatalf("Complete error=%v", err)
	}
	var streamErr error
	for _, err := range r.Stream(ctx, llm.CompletionRequest{}) {
		streamErr = err
	}
	if !errors.Is(streamErr, db.ErrBudgetExceeded) {
		t.Fatalf("Stream error=%v", streamErr)
	}
	if calls.Load() != 0 {
		t.Fatalf("paid requests were made despite budget: %d", calls.Load())
	}
}
func TestBudgetClampsRealRequestAndReleasesAfterMetering(t *testing.T) {
	var cap atomic.Int64
	pg, id, r := recorderBudgetFixture(t, func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(req.Body).Decode(&body)
		cap.Store(int64(body.MaxTokens))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`)
	})
	req := llm.CompletionRequest{Messages: []llm.Message{llm.UserText("hello")}, MaxTokens: 100}
	b, _ := json.Marshal(req)
	if err := pg.SetTokenBudget(id, int64(len(b))+20); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := r.Complete(WithTaskID(context.Background(), strconv.FormatInt(id, 10)), req)
	if err != nil {
		t.Fatal(err)
	}
	if cap.Load() != 20 {
		t.Fatalf("provider output cap=%d, want 20", cap.Load())
	}
	state, err := pg.TokenBudget(id, BudgetOwner())
	if err != nil {
		t.Fatal(err)
	}
	if state.Spent != 10 || state.Reserved != 0 {
		t.Fatalf("metering/hold mismatch: %+v", state)
	}
}
func TestBudgetRetainsUnknownHTTPFailure(t *testing.T) {
	pg, id, r := recorderBudgetFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "failed after provider accepted request", 500)
	})
	if err := pg.SetTokenBudget(id, 5000); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := r.Complete(WithTaskID(context.Background(), strconv.FormatInt(id, 10)), llm.CompletionRequest{})
	if err == nil {
		t.Fatal("expected HTTP failure")
	}
	state, err := pg.TokenBudget(id, BudgetOwner())
	if err != nil {
		t.Fatal(err)
	}
	if state.Uncertain <= 0 {
		t.Fatalf("unknown cost silently forgotten: %+v", state)
	}
}
