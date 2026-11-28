package agent

import (
	"context"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
)

func TestClientEvidenceRecordsClosedObservationWindow(t *testing.T) {
	start := time.Now().UTC()
	e, err := newClientEvidence(WithRunInfo(context.Background(), RunInfo{TaskID: 42}), &actool.ToolContext{WorkingDir: t.TempDir()}, 42, "android")
	if err != nil {
		t.Fatal(err)
	}
	e.fail(context.Background(), context.DeadlineExceeded)
	result, err := e.finish()
	if err != nil {
		t.Fatal(err)
	}
	end, err := time.Parse(time.RFC3339Nano, stringValue(e.report["completed_at"]))
	if err != nil || end.Before(start) || end.After(time.Now().UTC()) || !result.IsError || e.report["capture_complete"] != false {
		t.Fatalf("missing closed observation window or inflated result: %s", result.Flatten())
	}
}

func stringValue(v any) string { s, _ := v.(string); return s }
