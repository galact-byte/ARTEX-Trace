package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

// This opt-in test uses an authorized offline capture and an already installed
// browser. It does not replay requests, call a model, or control WeChat.
func TestMiniappCaptureBrowserProductFlow(t *testing.T) {
	script := os.Getenv("ARTEX_TEST_MINIAPP_UI_SCRIPT")
	if script == "" {
		t.Skip("requires an explicitly provided local browser check")
	}
	capture := os.Getenv("ARTEX_TEST_MINIAPP_CAPTURE")
	raw, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	m.traffic, err = traffic.Open(filepath.Join(m.dir, "traffic"), ":0")
	if err != nil {
		t.Fatal(err)
	}
	task, err := m.CreateTask("快递100外部抓包观察（非漏洞）", "仅核验离线报文与来源，不执行模型或网络重放", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	tid, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() { m.pg.Exec(`DELETE FROM task_archives WHERE task_id=$1`, tid); m.pg.DeleteTask(tid) })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())
	s.archiveWG.Wait()
	<-s.side.done
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	backend := httptest.NewServer(s.Handler())
	defer backend.Close()
	runBrowser := func(phase string, extra ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", script)
		cmd.Env = append(os.Environ(), "ARTEX_BROWSER_BACKEND="+backend.URL, "ARTEX_BROWSER_TOKEN="+token, "ARTEX_BROWSER_PHASE="+phase)
		cmd.Env = append(cmd.Env, extra...)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("browser %s: %v\n%s", phase, err, output)
		}
	}
	taskDir := filepath.Join(m.dir, "tasks", task.ID)
	if err := os.MkdirAll(taskDir, 0700); err != nil {
		t.Fatal(err)
	}
	taskImport := os.Getenv("ARTEX_TEST_MINIAPP_TASK_IMPORT") == "1"
	var imported traffic.CaptureImportResult
	if taskImport {
		m.mu.Lock()
		m.trafficOn = true
		m.mu.Unlock()
		var importer actool.CoreTool
		for _, candidate := range m.HostTools() {
			if candidate.Name() == "import_client_capture" {
				importer = candidate
			}
		}
		if importer == nil {
			t.Fatal("runtime capture importer missing")
		}
		if err := os.WriteFile(filepath.Join(taskDir, "capture.ndjson"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		callImport := func() traffic.CaptureImportResult {
			t.Helper()
			args, _ := json.Marshal(map[string]any{"capture_file": "capture.ndjson"})
			result, err := importer.Call(agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: tid}), args, &actool.ToolContext{WorkingDir: taskDir})
			if err != nil || result.IsError {
				t.Fatalf("task import: %v %s", err, result.Flatten())
			}
			var report struct {
				Import traffic.CaptureImportResult `json:"import"`
			}
			if err := json.Unmarshal([]byte(result.Flatten()), &report); err != nil {
				t.Fatal(err)
			}
			return report.Import
		}
		imported = callImport()
		if imported.Imported != 40 || imported.Existing != 0 || imported.Incomplete != 40 {
			t.Fatalf("first task import: %+v", imported)
		}
		duplicate := callImport()
		if duplicate.Existing != 40 || duplicate.Imported != 0 || duplicate.Incomplete != 40 {
			t.Fatalf("duplicate task import: %+v", duplicate)
		}
	} else {
		runBrowser("import")
		imported, err = m.traffic.ImportCapture(context.Background(), bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if imported.Existing != 40 || imported.Imported != 0 || imported.Incomplete != 40 {
			t.Fatalf("duplicate import after UI: %+v", imported)
		}
	}
	groups := map[string][]string{}
	err = m.traffic.ReadEvidence(context.Background(), imported.TrafficIDs, func(e traffic.EvidenceExchange) error {
		u, err := url.Parse(e.URL)
		if err != nil {
			return err
		}
		origin := u.Scheme + "://" + u.Host
		groups[origin] = append(groups[origin], e.ID)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tool := agent.ClientTrafficEvidenceTool(m.traffic)
	var summary string
	allFlows := 0
	for origin, ids := range groups {
		for len(ids) > 0 {
			n := min(20, len(ids))
			batch := ids[:n]
			ids = ids[n:]
			data, _ := json.Marshal(map[string]any{"capture_source_sha256": imported.SourceSHA256, "target_origin": origin, "traffic_ids": batch})
			result, err := tool.Call(agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: tid}), data, &actool.ToolContext{WorkingDir: taskDir})
			if err != nil || result.IsError {
				t.Fatalf("task association: %v %s", err, result.Flatten())
			}
			var report map[string]any
			if err := json.Unmarshal([]byte(result.Flatten()), &report); err != nil {
				t.Fatal(err)
			}
			if report["association_verified"] != false || report["capture_complete"] != false || report["source_platform"] != "external-capture" {
				t.Fatalf("overstated: %+v", report)
			}
			flows := report["flows"].([]any)
			allFlows += len(flows)
			summary = filepath.ToSlash(filepath.Join("tasks", task.ID, report["evidence_dir"].(string), "summary.md"))
		}
	}
	if allFlows != 40 {
		t.Fatalf("task flows: %d", allFlows)
	}
	var findings int
	err = m.pg.QueryRow(`SELECT COUNT(*) FROM findings WHERE task_id=$1`, tid).Scan(&findings)
	if err != nil || findings != 0 {
		t.Fatalf("homepage invented findings: %v %v", findings, err)
	}
	runBrowser("evidence", "ARTEX_BROWSER_SUMMARY="+summary, "ARTEX_BROWSER_SOURCE="+imported.SourceSHA256)
	t.Logf("40 real exchanges imported (task_tool=%v); %d task evidence copies; 0 findings; source %s", taskImport, allFlows, imported.SourceSHA256)
	if output := os.Getenv("ARTEX_TEST_MINIAPP_OUTPUT"); output != "" {
		data, _ := json.MarshalIndent(map[string]any{"import": imported, "task_flows": allFlows, "findings": findings, "summary": summary, "model_calls": 0, "request_replays": 0, "limits": []string{"offline evidence only", "not client identity verification", "not complete capture", "not a vulnerability finding"}}, "", "  ")
		name := "browser-product-verification.json"
		if taskImport {
			name = "task-tool-product-verification.json"
		}
		if err := os.WriteFile(filepath.Join(output, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
