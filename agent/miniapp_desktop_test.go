package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/assessment"
	actool "github.com/Autumn-27/norma/tool"
)

func TestMiniappDesktopPersistedScopeRejectsWideningBeforeAnyCapture(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skip("requires isolated test database")
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	task, err := d.CreateTaskWithOptions("desktop scope fixture", "no network calls", db.TaskCreateOptions{Assessment: &assessment.Input{Kind: "miniapp", Target: "快递100", Options: assessment.Options{Mode: "desktop", Domains: []string{"m.kuaidi100.com", "m.kuaidihelp.com"}, CaptureSeconds: 10, CaptureConsent: true}}})
	if err != nil {
		t.Fatal(err)
	}
	tools := NewToolSet(d.Exploration(task.ExplorationID), "worker")
	tools.SetTaskID(task.ID)
	t.Setenv("ARTEX_MINIAPP_BURP_JAR", filepath.Join(t.TempDir(), "missing.jar"))
	for _, change := range []string{"domain", "duration", "consent", "target", "developer", "unchanged"} {
		t.Run(change, func(t *testing.T) {
			in := miniappAssessmentInput{Mode: "desktop", Target: "快递100", Domains: []string{"m.kuaidi100.com", "m.kuaidihelp.com"}, CaptureSeconds: 10, CaptureConsent: true}
			switch change {
			case "domain":
				in.Domains = []string{"example.com"}
			case "duration":
				in.CaptureSeconds = 180
			case "consent":
				in.CaptureConsent = false
			case "target":
				in.Target = "other"
			case "developer":
				in.ProjectDir = "E:/unauthorized"
			}
			raw, _ := json.Marshal(in)
			work := t.TempDir()
			result, err := tools.miniappInspection().Call(WithRunInfo(context.Background(), RunInfo{TaskID: task.ID}), raw, &actool.ToolContext{WorkingDir: work})
			if err != nil || !result.IsError {
				t.Fatalf("expected safe failure: %v %s", err, result.Flatten())
			}
			expected := "授权不一致"
			if change == "unchanged" {
				expected = "需要已有Java"
			}
			if !strings.Contains(result.Flatten(), expected) {
				t.Fatalf("wrong rejection boundary: %s", result.Flatten())
			}
			entries, _ := os.ReadDir(work)
			if len(entries) != 0 {
				t.Fatal("refused capture wrote task evidence or owner receipt")
			}
		})
	}
}

func TestMiniappCaptureSummaryRejectsOutOfScopeAndMalformedRecords(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"host": "m.kuaidi100.com", "port": 443, "tls": true, "request": []byte("GET /route HTTP/1.1\r\nHost: m.kuaidi100.com\r\n\r\n"), "response": []byte("HTTP/1.1 200 OK\r\n\r\n")})
	summary, err := miniappCaptureSummary(raw, []string{"m.kuaidi100.com"})
	if err != nil || len(summary) != 1 || summary[0]["path"] != "/route" {
		t.Fatalf("valid evidence rejected: %v %v", summary, err)
	}
	for _, data := range [][]byte{raw, []byte(`{"host":"m.kuaidihelp.com","port":80,"tls":false}`), []byte("{broken")} {
		if _, err := miniappCaptureSummary(data, []string{"example.com"}); err == nil {
			t.Fatal("invalid or out-of-scope evidence accepted")
		}
	}
}

func TestMiniappCaptureSummaryBoundsPreview(t *testing.T) {
	request := base64.StdEncoding.EncodeToString([]byte("GET /" + strings.Repeat("x", 4096) + " HTTP/1.1\r\nHost: m.kuaidi100.com\r\n\r\n"))
	row := `{"host":"m.kuaidi100.com","port":443,"tls":true,"request":"` + request + `"}` + "\n"
	summary, err := miniappCaptureSummary([]byte(strings.Repeat(row, 101)), []string{"m.kuaidi100.com"})
	if err != nil || len(summary) > 100 {
		t.Fatalf("unbounded evidence preview: count=%d error=%v", len(summary), err)
	}
	if len(summary[0]["path"].(string)) > 2051 {
		t.Fatal("unbounded path in model-facing preview")
	}
}

func TestMiniappDesktopRequiresPersistedTaskConsent(t *testing.T) {
	tool, tc := miniappFixture(t)
	result, _ := androidCall(t, tool, tc, map[string]any{"mode": "desktop", "target": "快递100", "domains": []string{"m.kuaidi100.com", "m.kuaidihelp.com"}, "capture_seconds": 10, "capture_consent": true})
	text := result.Flatten()
	if !result.IsError || !strings.Contains(text, "已保存") {
		t.Fatalf("must reject model-only consent without a persisted task scope: %s", text)
	}
}
func TestMiniappDesktopValidatesScopeBeforeStartingRuntime(t *testing.T) {
	for _, input := range []map[string]any{
		{"mode": "desktop", "target": "test", "domains": []string{"*.example.com"}, "capture_seconds": 10, "capture_consent": true},
		{"mode": "desktop", "target": "test", "domains": []string{"example.com"}, "capture_seconds": 181, "capture_consent": true},
		{"mode": "desktop", "target": "test", "domains": []string{"example.com"}, "capture_seconds": 10},
	} {
		tool, tc := miniappFixture(t)
		result, _ := androidCall(t, tool, tc, input)
		if !result.IsError {
			t.Fatal("invalid scope accepted")
		}
	}
}
