package llmrec

import (
	"context"
	"errors"
	"iter"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	"github.com/google/uuid"
)

type completeProvider struct{}

func (completeProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(func(llm.StreamEvent, error) bool) {}
}

func (completeProvider) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	return llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.ContentBlock{
			{Type: llm.BlockThinking, Thinking: "reasoning"},
			llm.TextBlock("answer"),
		},
	}, "stop", llm.Usage{InputTokens: 7, OutputTokens: 3}, nil
}

func TestTaskIDContextUsesExplicitRegistryID(t *testing.T) {
	ctx := WithTaskID(context.Background(), " 42 ")
	if got := TaskIDFrom(ctx); got != "42" {
		t.Fatalf("TaskIDFrom()=%q want 42", got)
	}
	if got := TaskIDFrom(WithTaskID(ctx, "   ")); got != "42" {
		t.Fatalf("blank task id should preserve parent context, got %q", got)
	}
	if got := TaskIDFrom(nil); got != "" {
		t.Fatalf("nil context returned %q", got)
	}
}

func TestParseSessionFallbackIsExplorationScoped(t *testing.T) {
	taskID, worker := parseSession("exp12-worker-i99")
	if taskID != "12" || worker != "worker" {
		t.Fatalf("parseSession()=(%q,%q)", taskID, worker)
	}
	if taskID, worker := parseSession("not-a-task"); taskID != "" || worker != "" {
		t.Fatalf("unexpected non-session parse: (%q,%q)", taskID, worker)
	}
}

func TestCompleteForwardsAtomicResponse(t *testing.T) {
	recorder := Wrap(completeProvider{}, nil, "model", "profile", "", "", func() bool { return false })
	msg, stopReason, usage, err := recorder.Complete(context.Background(), llm.CompletionRequest{})
	if err != nil {
		t.Fatalf("Complete() error: %v", err)
	}
	if got := msg.Text(); got != "answer" {
		t.Fatalf("Complete() text=%q want answer", got)
	}
	if stopReason != "stop" {
		t.Fatalf("Complete() stop reason=%q want stop", stopReason)
	}
	if usage.InputTokens != 7 || usage.OutputTokens != 3 {
		t.Fatalf("Complete() usage=%+v", usage)
	}
}

type meteredStreamProvider struct{ completeProvider }

func (meteredStreamProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		if !yield(llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 23}}, nil) {
			return
		}
		if !yield(llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{OutputTokens: 5}}, nil) {
			return
		}
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}

func TestStreamLatencyExcludesDeferredConsumption(t *testing.T) {
	dsn := os.Getenv("ARTEX_PG_DSN")
	if dsn == "" {
		t.Skip("requires isolated ARTEX_PG_DSN")
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	if err := pg.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	profile := "deferred-stream-" + uuid.NewString()
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })
	recorder := Wrap(meteredStreamProvider{}, pg, "fixture", profile, "", "", func() bool { return false })
	stream := recorder.Stream(t.Context(), llm.CompletionRequest{})
	time.Sleep(300 * time.Millisecond)
	consumedAt := time.Now()
	for _, err := range stream {
		if err != nil {
			t.Fatal(err)
		}
	}
	consumedMs := time.Since(consumedAt).Milliseconds()
	var latency, count int64
	if err := pg.QueryRow(`SELECT count(*),max(latency_ms) FROM llm_usage WHERE profile_name=$1`, profile).Scan(&count, &latency); err != nil {
		t.Fatal(err)
	}
	if count != 1 || latency > consumedMs+100 {
		t.Fatalf("deferred consumption counted as provider latency: rows=%d latency=%dms consumption=%dms", count, latency, consumedMs)
	}
}

func TestModelTimingRecordsActualCalls(t *testing.T) {
	dsn := os.Getenv("ARTEX_PG_DSN")
	if dsn == "" {
		t.Skip("requires isolated ARTEX_PG_DSN")
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	if err := pg.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"complete", "stream", "error", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			task, err := pg.CreateTask("timing "+mode, "fixture", nil, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer pg.DeleteTask(task.ID)
			provider := timingProvider{fail: mode == "error"}
			recorder := Wrap(provider, pg, "fixture", "timing", "", "", func() bool { return false })
			ctx := WithTaskID(t.Context(), strconv.FormatInt(task.ID, 10))
			if mode == "complete" {
				_, _, _, err = recorder.Complete(ctx, llm.CompletionRequest{})
			} else {
				stream := recorder.Stream(ctx, llm.CompletionRequest{})
				time.Sleep(100 * time.Millisecond)
				for _, callErr := range stream {
					err = callErr
					if mode == "cancel" {
						break
					}
				}
			}
			if (err != nil) != (mode == "error") {
				t.Fatalf("mode=%s err=%v", mode, err)
			}
			var count int
			var elapsed int64
			var outcome string
			err = pg.QueryRow(`SELECT count(*),COALESCE(max(EXTRACT(EPOCH FROM (ended_at-started_at))*1000),0)::bigint,COALESCE(max(outcome),'') FROM task_timing_spans WHERE task_id=$1 AND kind='model' AND ended_at IS NOT NULL`, task.ID).Scan(&count, &elapsed, &outcome)
			if err != nil {
				t.Fatal(err)
			}
			want := "ok"
			if mode == "error" {
				want = "error"
			}
			if mode == "cancel" {
				want = "interrupted"
			}
			if count != 1 || elapsed < 15 || elapsed > 95 || outcome != want {
				t.Fatalf("missing or invalid model interval: count=%d elapsed=%d outcome=%q want=%s", count, elapsed, outcome, want)
			}
		})
	}
}

type timingProvider struct{ fail bool }

func (p timingProvider) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	time.Sleep(20 * time.Millisecond)
	if p.fail {
		return llm.Message{}, "", llm.Usage{}, errors.New("fixture failure")
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("done")}}, "stop", llm.Usage{}, nil
}
func (p timingProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		time.Sleep(20 * time.Millisecond)
		if p.fail {
			yield(llm.StreamEvent{}, errors.New("fixture failure"))
			return
		}
		if !yield(llm.StreamEvent{Type: llm.SETextDelta, Text: "done"}, nil) {
			return
		}
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}

func TestSideUsageRecordedOnceOnConsumerCancellation(t *testing.T) {
	dsn := os.Getenv("ARTEX_PG_DSN")
	if dsn == "" {
		t.Skip("requires isolated ARTEX_PG_DSN")
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	if err := pg.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	for _, early := range []bool{false, true} {
		profile := "btw-metering-" + uuid.NewString()
		ctx, cancel := context.WithCancel(transcript.WithSessionID(t.Context(), "exp0-btw-test"))
		recorder := Wrap(meteredStreamProvider{}, pg, "fixture", profile, "", "", func() bool { return false })
		for event, err := range recorder.Stream(ctx, llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
			if early && event.Type == llm.SEMessageDelta {
				cancel()
				break // Consumer exits before the provider can return a cancellation event.
			}
		}
		cancel()
		var count, input, output int
		var worker, status string
		err = pg.QueryRow(`SELECT count(*),max(input_tokens),max(output_tokens),max(worker),max(status)
FROM llm_usage WHERE profile_name=$1`, profile).Scan(&count, &input, &output, &worker, &status)
		_, _ = pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile)
		if err != nil {
			t.Fatal(err)
		}
		wantStatus := "ok"
		if early {
			wantStatus = "error"
		}
		if count != 1 || input != 23 || output != 5 || worker != "btw" || status != wantStatus {
			t.Fatalf("early=%v: count=%d usage=%d/%d worker=%q status=%q", early, count, input, output, worker, status)
		}
	}
}
