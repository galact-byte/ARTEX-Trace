package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/assessment"
	"github.com/Autumn-27/norma/transcript"
)

func TestAndroidAppWorkerPersistsExecutionAndKeepsEvidenceInDeviceCheck(t *testing.T) {
	androidFixture(t)
	t.Setenv("ARTEX_ANDROID_SOURCE", `<hierarchy><node package="org.example.fixture"/></hierarchy>`)
	runAndroidAppWorker(t, androidAPK(t), "", t.TempDir())
}

func TestAndroidAppExistingAuthorizedEmulatorWorker(t *testing.T) {
	apk, serial, evidence := os.Getenv("ARTEX_TEST_APP_APK"), os.Getenv("ARTEX_TEST_APP_SERIAL"), os.Getenv("ARTEX_TEST_APP_EVIDENCE")
	if apk == "" || serial != "127.0.0.1:16416" || evidence == "" || os.Getenv("ARTEX_TEST_APP_APPROVED") != "1" {
		t.Skip("requires explicit approval, the isolated MuMu index 1, an existing test APK and independent evidence directory")
	}
	if !filepath.IsAbs(evidence) {
		t.Fatal("evidence directory must be absolute")
	}
	if err := os.MkdirAll(evidence, 0700); err != nil {
		t.Fatal(err)
	}
	work, err := os.MkdirTemp(evidence, "worker-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("real device=%s APK=%s evidence=%s", serial, apk, work)
	runAndroidAppWorker(t, apk, serial, work)
}

func runAndroidAppWorker(t *testing.T, apk, serial, work string) {
	t.Helper()
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skip("requires isolated test database")
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	task, err := d.CreateTaskWithOptions("uploaded APK execution integration", "authorized test emulator only; no proxy, login, certificate or data changes", db.TaskCreateOptions{Assessment: &assessment.Input{Kind: "android", Target: apk, Options: assessment.Options{Mode: "emulator", Serial: serial}}})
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
		if payload.Check == "device" {
			intent = n
		}
	}
	if intent == nil {
		t.Fatal("automatic emulator call not persisted in device intent")
	}
	base, hook := &assessmentFinalProvider{}, &assessmentHook{}
	worker := NewWorker(base, "fixture", work, transcript.NewStore(filepath.Join(work, "transcripts")), 0, 4)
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
		t.Fatalf("decode hook tool result: %v", err)
	}
	var report struct {
		State              string `json:"state"`
		TargetPageObserved bool   `json:"target_page_observed"`
	}
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatalf("decode Android report: %v", err)
	}
	if hook.pre != 1 || hook.post != 1 || report.State != "observed" || !report.TargetPageObserved {
		t.Fatalf("actual Android result not received by worker: %+v", hook)
	}
	if base.calls != 1 {
		t.Fatalf("model must review the actual native result, calls=%d", base.calls)
	}
	result, err := d.TaskAssessment(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range result.Checks {
		if check.ID == "device" && (check.ToolResults != 1 || check.ToolErrors != 0) {
			t.Fatalf("device call not recorded: %+v", check)
		}
		if check.ID != "device" && check.ToolResults != 0 {
			t.Fatalf("device evidence leaked: %+v", check)
		}
	}
	if _, _, err := worker.Execute(t.Context(), "worker", task.ID, nil, ts, intent, hook, emit, nil, nil); err != nil {
		t.Fatal(err)
	}
	if hook.pre != 1 {
		t.Fatal("resume repeated installation or launch")
	}
	t.Logf("task=%d device-intent=%d native-results=1 other-check-results=0 model=local-fixture resume-repeats=0", task.ID, intent.ID)
}
