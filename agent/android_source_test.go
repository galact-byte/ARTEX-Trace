package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAndroidSourceRetriesTransientNullRootAndPreservesAttempts(t *testing.T) {
	tool, tc := androidFixture(t)
	t.Setenv("ARTEX_ANDROID_SOURCE_FIRST_NULL", filepath.Join(t.TempDir(), "source-attempted"))
	res, report := androidCall(t, tool, tc, map[string]any{
		"mode": "workflow", "serial": "emulator-5554", "package_id": "com.android.settings", "identity": "test-device",
		"steps": []map[string]any{{"action": "source"}, {"action": "screenshot"}},
	})
	if res.IsError || report["state"] != "observed" || len(report["steps"].([]any)) != 2 {
		t.Fatalf("transient page acquisition failure was not recovered: %s", res.Flatten())
	}
	dir := filepath.Join(tc.WorkingDir, report["evidence_dir"].(string))
	for _, c := range []struct{ file, content string }{
		{"step-01.stdout", "ERROR: null root node"},
		{"step-01-retry-1.stdout", "<hierarchy"},
		{"step-01.xml", `package="com.android.settings"`},
	} {
		raw, err := os.ReadFile(filepath.Join(dir, c.file))
		if err != nil || !strings.Contains(string(raw), c.content) {
			t.Errorf("source attempt evidence missing: %s: %q err=%v", c.file, raw, err)
		}
	}
}

func TestAndroidSourceRequiresActualPageInsteadOfDumpStatus(t *testing.T) {
	for _, tt := range []struct {
		name   string
		output string
		valid  bool
	}{
		{name: "actual page", valid: true},
		{name: "status only", output: "UI hierchary dumped to: /dev/tty\n"},
		{name: "empty output", output: ""},
		{name: "malformed XML", output: "<hierarchy><node></hierarchy>"},
		{name: "truncated XML", output: "<hierarchy><node/>"},
		{name: "persistent null root", output: "ERROR: null root node returned by UiTestAutomationBridge.\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tool, tc := androidFixture(t)
			if !tt.valid {
				t.Setenv("ARTEX_ANDROID_SOURCE", tt.output)
			}
			res, report := androidCall(t, tool, tc, map[string]any{
				"mode": "workflow", "serial": "emulator-5554", "package_id": "com.android.settings", "identity": "test-device",
				"steps": []map[string]any{{"action": "source"}, {"action": "screenshot"}},
			})
			if tt.valid {
				if res.IsError || report["state"] != "observed" {
					t.Fatal(res.Flatten())
				}
				source, err := os.ReadFile(filepath.Join(tc.WorkingDir, report["evidence_dir"].(string), "step-01.xml"))
				if err != nil || !strings.Contains(string(source), `package="com.android.settings"`) || strings.Contains(string(source), "dumped to:") {
					t.Fatalf("page XML was not independently preserved: %q err=%v", source, err)
				}
			} else {
				if !res.IsError || report["state"] != "partial" {
					t.Fatalf("missing or malformed page was reported as complete: %s", res.Flatten())
				}
				if len(report["steps"].([]any)) != 1 {
					t.Fatal("workflow continued after invalid page evidence")
				}
				if tt.name == "persistent null root" {
					commands, err := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
					if err != nil || strings.Count(string(commands), `"uiautomator","dump"`) != 3 {
						t.Fatalf("null-root retries were not bounded to three attempts: %s err=%v", commands, err)
					}
				}
				raw, err := os.ReadFile(filepath.Join(tc.WorkingDir, report["evidence_dir"].(string), "step-01.stdout"))
				if err != nil || string(raw) != tt.output {
					t.Fatalf("failed page output was not preserved: %q err=%v", raw, err)
				}
			}
		})
	}
}
