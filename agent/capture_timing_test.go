package agent

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/tasktiming"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
)

// Missing event pairing must not silently turn a real tool call into zero time.
func TestCapturePersistsToolTiming(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		t.Fatal(err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	for _, mode := range []string{"ok", "error", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			task, err := pg.CreateTask("tool timing "+mode, "fixture", nil, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer pg.DeleteTask(task.ID)
			ctx, cancel := context.WithCancel(tasktiming.WithTask(t.Context(), pg, strconv.FormatInt(task.ID, 10)))
			defer cancel()
			turns := 0
			provider := captureUsageProvider{stream: func(_ context.Context, yield func(llm.StreamEvent, error) bool) {
				turns++
				events := []llm.StreamEvent{{Type: llm.SETextDelta, Text: "done"}, {Type: llm.SEMessageDelta, StopReason: "end_turn"}}
				if turns == 1 {
					events = []llm.StreamEvent{{Type: llm.SEToolUseStart, ToolID: "timing-call", ToolName: "TimingProbe"}, {Type: llm.SEToolInputJSON, Text: `{}`}, {Type: llm.SEMessageDelta, StopReason: "tool_use"}}
				}
				for _, ev := range events {
					if !yield(ev, nil) {
						return
					}
				}
			}}
			probe := tool.Build(tool.Spec{Name: "TimingProbe", Schema: map[string]any{"type": "object"}, Run: func(context.Context, json.RawMessage, *tool.ToolContext) (tool.Result, error) {
				time.Sleep(20 * time.Millisecond)
				if mode == "cancel" {
					cancel()
					return tool.Result{}, context.Canceled
				}
				if mode == "error" {
					return tool.Errorf("fixture failure"), nil
				}
				return tool.Text("ok"), nil
			}})
			_, _, err = captureRun(ctx, agentcore.Options{Provider: provider, Tools: []tool.CoreTool{probe}, PermissionMode: permission.ModeBypass, WorkingDir: t.TempDir(), MaxTurns: 2}, "fixture", nil)
			if mode != "cancel" && err != nil {
				t.Fatal(err)
			}
			var count int
			var ms int64
			var outcome string
			err = pg.QueryRow(`SELECT count(*),COALESCE(max(EXTRACT(EPOCH FROM (ended_at-started_at))*1000),0)::bigint,COALESCE(max(outcome),'') FROM task_timing_spans WHERE task_id=$1 AND kind='tool' AND ended_at IS NOT NULL`, task.ID).Scan(&count, &ms, &outcome)
			if err != nil {
				t.Fatal(err)
			}
			want := mode
			if mode == "cancel" {
				want = "interrupted"
			}
			if count != 1 || ms < 15 || outcome != want {
				t.Fatalf("missing tool interval: rows=%d ms=%d outcome=%q want=%q", count, ms, outcome, want)
			}
		})
	}
}
