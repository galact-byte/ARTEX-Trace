package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
)

// This opt-in test opens Android Settings only; it never installs, resets,
// changes settings, or sends input to an existing user application.
func TestAndroidExistingDevicePreservesRealScreenAndPageEvidence(t *testing.T) {
	serial := os.Getenv("ARTEX_TEST_ANDROID_SERIAL")
	if serial == "" {
		t.Skip("ARTEX_TEST_ANDROID_SERIAL must explicitly select an authorized test device")
	}
	base := os.Getenv("ARTEX_TEST_ANDROID_EVIDENCE_DIR")
	if !filepath.IsAbs(base) {
		t.Fatal("ARTEX_TEST_ANDROID_EVIDENCE_DIR must be an absolute evidence directory")
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	work, err := os.MkdirTemp(base, "run-")
	if err != nil {
		t.Fatal(err)
	}
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	var selected actool.CoreTool
	for _, tool := range ts.WorkerTools() {
		if tool.Name() == "inspect_android" {
			selected = tool
		}
	}
	if selected == nil {
		t.Fatal("Android workflow missing from actual worker tools")
	}
	ctx, cancel := context.WithTimeout(WithRunInfo(context.Background(), RunInfo{TaskID: 42, IntentID: 7}), 90*time.Second)
	defer cancel()
	call := func(input map[string]any) map[string]any {
		t.Helper()
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		result, err := selected.Call(ctx, data, &actool.ToolContext{WorkingDir: work})
		if err != nil {
			t.Fatal(err)
		}
		var report map[string]any
		if err := json.Unmarshal([]byte(result.Flatten()), &report); err != nil {
			t.Fatal(err)
		}
		if result.IsError || report["state"] != "observed" {
			t.Fatalf("Android operation incomplete; evidence=%s result=%s", work, result.Flatten())
		}
		return report
	}
	devices := call(map[string]any{"mode": "devices", "timeout_seconds": 30})
	found := false
	for _, item := range devices["devices"].([]any) {
		device := item.(map[string]any)
		if device["serial"] == serial && device["state"] == "device" {
			found = true
		}
	}
	if !found {
		t.Fatalf("explicit test device %q not ready", serial)
	}
	report := call(map[string]any{
		"mode": "workflow", "serial": serial, "identity": "authorized-system-settings-test", "package_id": "com.android.settings", "timeout_seconds": 60,
		"steps": []map[string]any{{"action": "launch", "activity": ".Settings"}, {"action": "screenshot"}, {"action": "source"}},
	})
	if report["serial"] != serial || report["capture_complete"] != false || report["identity_verified"] != false {
		t.Fatalf("incorrect device attribution or certainty: %s", work)
	}
	if len(report["steps"].([]any)) != 3 {
		t.Fatal("device workflow did not complete all three steps")
	}
	evidence := filepath.Join(work, report["evidence_dir"].(string))
	screen, err := os.ReadFile(filepath.Join(evidence, "step-02.stdout"))
	if err != nil {
		t.Fatal(err)
	}
	image, err := png.Decode(bytes.NewReader(screen))
	if err != nil || image.Bounds().Dx() == 0 || image.Bounds().Dy() == 0 {
		t.Fatalf("invalid real screenshot: %v", err)
	}
	source, err := os.ReadFile(filepath.Join(evidence, "step-03.stdout"))
	if err != nil {
		t.Fatal(err)
	}
	start := bytes.Index(source, []byte("<?xml"))
	if start < 0 {
		t.Fatalf("no XML page evidence; raw evidence=%s", evidence)
	}
	var hierarchy struct {
		XMLName xml.Name `xml:"hierarchy"`
		Nodes   []struct {
			Package string `xml:"package,attr"`
		} `xml:"node"`
	}
	// uiautomator appends a status line after the XML document.
	end := bytes.Index(source[start:], []byte("</hierarchy>"))
	if end < 0 {
		t.Fatal("page XML was truncated")
	}
	if err := xml.Unmarshal(source[start:start+end+len("</hierarchy>")], &hierarchy); err != nil {
		t.Fatal(err)
	}
	settings := false
	for _, node := range hierarchy.Nodes {
		if node.Package == "com.android.settings" {
			settings = true
		}
	}
	if !settings {
		t.Fatalf("captured a different app instead of Settings; evidence=%s", evidence)
	}
	if err := os.WriteFile(filepath.Join(evidence, "review.png"), screen, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("device=%s screen=%dx%d evidence=%s", serial, image.Bounds().Dx(), image.Bounds().Dy(), evidence)
}
