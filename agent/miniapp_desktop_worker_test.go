package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/assessment"
	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

func TestMiniappDesktopAuthorizedLiveWorker(t *testing.T) {
	root := os.Getenv("ARTEX_TEST_MINIAPP_WORKER_EVIDENCE")
	if os.Getenv("ARTEX_TEST_MINIAPP_WORKER_APPROVED") != "1" || !filepath.IsAbs(root) {
		t.Skip("requires explicit approval, the running Kuaidi100 miniapp, existing trusted Burp installation, local Mihomo and independent evidence directory")
	}
	dsn, _, err := db.DSN()
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	work, err := os.MkdirTemp(root, "worker-")
	if err != nil {
		t.Fatal(err)
	}
	task, err := d.CreateTaskWithOptions("authorized Kuaidi100 live capture", "Only p.kuaidi100.com and cdn.kuaidi100.com; background gameqa; no login, submission, replay, system proxy or certificate changes", db.TaskCreateOptions{Assessment: &assessment.Input{Kind: "miniapp", Target: "快递100", Options: assessment.Options{Mode: "desktop", Domains: []string{"p.kuaidi100.com", "cdn.kuaidi100.com"}, CaptureSeconds: 75, CaptureConsent: true}}})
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
		var payload struct {
			Check string `json:"assessment_check_id"`
		}
		if err := json.Unmarshal(n.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Check == "requests" {
			intent = n
		}
	}
	if intent == nil {
		t.Fatal("missing persisted capture intent")
	}
	t.Logf("task=%d intent=%d work=%s", task.ID, intent.ID, work)
	provider, hook := &assessmentFinalProvider{}, &assessmentHook{}
	worker := NewWorker(provider, "fixture", work, transcript.NewStore(filepath.Join(work, "transcripts")), 0, 4)
	worker.SetNonStreaming(func() bool { return true })
	emit := func(a db.Activity) {
		if _, err := ts.AppendActivity(a); err != nil {
			t.Error(err)
		}
	}
	if _, _, err := worker.Execute(t.Context(), "worker", task.ID, nil, ts, intent, hook, emit, nil, nil); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := json.Unmarshal([]byte(hook.result), &raw); err != nil {
		t.Fatal(err)
	}
	var report struct {
		State       string           `json:"state"`
		CaptureFile string           `json:"capture_file"`
		Records     []map[string]any `json:"capture_records"`
		Session     struct {
			Restored bool `json:"restored"`
		} `json:"capture_session"`
	}
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	if report.State != "observed" || !report.Session.Restored || len(report.Records) == 0 || hook.pre != 1 || hook.post != 1 || provider.calls != 1 {
		t.Fatalf("live capture failed: %s", raw)
	}
	snapshot, err := d.TaskAssessment(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range snapshot.Checks {
		if check.ID == "requests" && (check.ToolResults != 1 || check.ToolErrors != 0) {
			t.Fatalf("capture not recorded: %+v", check)
		}
		if check.ID != "requests" && check.ToolResults != 0 {
			t.Fatalf("evidence leaked to another check: %+v", check)
		}
	}
	runDir := filepath.Join(work, "tasks", strconv.FormatInt(task.ID, 10), "i"+strconv.FormatInt(intent.ID, 10))
	store, err := traffic.Open(filepath.Join(work, "traffic"), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := WithRunInfo(t.Context(), RunInfo{TaskID: task.ID, ExplorationID: task.ExplorationID, IntentID: intent.ID})
	args, _ := json.Marshal(map[string]any{"capture_file": report.CaptureFile})
	imported, err := ClientCaptureImportTool(store).Call(ctx, args, &actool.ToolContext{WorkingDir: runDir})
	if err != nil || imported.IsError {
		t.Fatalf("real capture import failed: %v %s", err, imported.Flatten())
	}
	var importedReport map[string]any
	if err := json.Unmarshal([]byte(imported.Flatten()), &importedReport); err != nil {
		t.Fatal(err)
	}
	counts := importedReport["import"].(map[string]any)
	if counts["imported"].(float64) < 1 {
		t.Fatalf("no complete real exchanges imported: %s", imported.Flatten())
	}
	if _, _, err := worker.Execute(t.Context(), "worker", task.ID, nil, ts, intent, hook, emit, nil, nil); err != nil {
		t.Fatal(err)
	}
	if hook.pre != 1 {
		t.Fatal("resume repeated live capture")
	}
	evidence := map[string]any{"task_id": task.ID, "intent_id": intent.ID, "capture_report": json.RawMessage(raw), "import_report": importedReport, "capture_tool_results": 1, "other_check_tool_results": 0, "resume_repeated_capture": false, "model": "local fixture; no live LLM or vulnerability verification"}
	data, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "live-worker-result.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("task=%d real-records=%d imported=%v incomplete=%v resumed-capture=0 evidence=%s", task.ID, len(report.Records), counts["imported"], counts["incomplete"], work)
}
