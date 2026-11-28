package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

func TestClientTrafficAssociationKeepsRawEvidenceAndUncertainty(t *testing.T) {
	s, finding, _ := trafficEvidenceServer(t)
	f, err := s.m.pg.GetFinding(finding.FindingID)
	if err != nil || f == nil || f.TaskID == nil {
		t.Fatal("missing task", err)
	}
	taskID := *f.TaskID
	s.m.mu.Lock()
	s.m.trafficOn = true
	s.m.mu.Unlock()
	var tool actool.CoreTool
	for _, candidate := range s.m.HostTools() {
		if candidate.Name() == "associate_client_traffic" {
			tool = candidate
		}
	}
	if tool == nil {
		t.Fatal("client traffic association is missing from runtime host tools")
	}
	row, err := s.m.pg.GetTool(tool.Name())
	if err != nil || row == nil || !contains(row.Agents, "worker") {
		t.Fatal("association not in bindable tool catalog", err)
	}
	caps := catalogCapabilities([]*db.Tool{row})
	if len(caps) != 1 || caps[0].Runtime.Origin != "native" || caps[0].Runtime.Status != "provided" {
		t.Errorf("native association misclassified: %+v", caps)
	}
	s.m.mu.Lock()
	s.m.trafficOn = false
	s.m.mu.Unlock()
	if len(s.m.HostTools()) != 0 {
		t.Fatal("capture-off unexpectedly exposes traffic tools")
	}
	s.m.mu.Lock()
	s.m.trafficOn = true
	s.m.mu.Unlock()
	work := t.TempDir()
	tc := &actool.ToolContext{WorkingDir: work}
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: taskID, IntentID: 9})
	t.Run("runtime binding filters", func(t *testing.T) {
		oldResolve := agent.ToolResolve
		oldBinding := agent.FindingTrafficBindingEnabled
		defer func() { agent.ToolResolve = oldResolve; agent.FindingTrafficBindingEnabled = oldBinding }()
		wireTools(s.m.pg, nil)
		bindings, _ := json.Marshal(row.Agents)
		defer s.m.pg.UpdateTool(row.Key, row.Description, row.Schema, bindings, row.Enabled)
		hasAssociation := func(tools []actool.CoreTool) bool {
			for _, candidate := range tools {
				if candidate.Name() == tool.Name() {
					return true
				}
			}
			return false
		}
		if got := agent.ToolResolve(ctx, "planner", []actool.CoreTool{tool}); hasAssociation(got) {
			t.Fatal("worker-only host tool leaked to planner")
		}
		if got := agent.ToolResolve(ctx, "worker", []actool.CoreTool{tool}); !hasAssociation(got) {
			t.Fatal("association was filtered from bound worker")
		}
		if err := s.m.pg.UpdateTool(row.Key, row.Description, row.Schema, bindings, false); err != nil {
			t.Fatal(err)
		}
		if got := agent.ToolResolve(ctx, "worker", []actool.CoreTool{tool}); hasAssociation(got) {
			t.Fatal("disabled association still callable through assembly")
		}
	})
	now := time.Now().UTC().Truncate(time.Second)
	original := bytes.Repeat([]byte{0, 255, 65, 10}, 30)
	seedServerEvidenceFlow(t, s, "client-flow", original)
	requestBody := []byte{255, 0, 13, 10, 65}
	if _, err := s.m.traffic.DB().Exec(`UPDATE exchange_bodies SET req_body=? WHERE id='client-flow'`, requestBody); err != nil {
		t.Fatal(err)
	}
	if _, err := s.m.traffic.DB().Exec(`UPDATE exchanges SET ts=?,req_len=?,url='https://evidence.local/private' WHERE id='client-flow'`, now.Unix(), len(requestBody)); err != nil {
		t.Fatal(err)
	}
	report := map[string]any{"task_id": taskID, "platform": "android", "mode": "workflow", "state": "partial", "observed_at": now.Add(-time.Second).Format(time.RFC3339Nano), "completed_at": now.Add(time.Second).Format(time.RFC3339Nano), "serial": "emulator-fixture", "package_id": "org.example.fixture", "identity": "role-A", "identity_verified": false, "capture_complete": false}
	if err := os.Mkdir(filepath.Join(work, "original"), 0700); err != nil {
		t.Fatal(err)
	}
	saveReport := func() []byte {
		t.Helper()
		data, _ := json.Marshal(report)
		if err := os.WriteFile(filepath.Join(work, "original", "assessment.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		return data
	}
	source := saveReport()
	args := map[string]any{"assessment_file": "original/assessment.json", "target_origin": "https://evidence.local", "traffic_ids": []string{"client-flow"}}
	call := func(callCtx context.Context) (actool.Result, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(args)
		res, err := tool.Call(callCtx, raw, tc)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		_ = json.Unmarshal([]byte(res.Flatten()), &body)
		return res, body
	}
	res, body := call(ctx)
	if res.IsError || body["capture_complete"] != false || body["verification"] != "unverified" || body["association_verified"] != false || body["source_state"] != "partial" || body["task_id"] != float64(taskID) {
		t.Fatalf("inflated/missing attribution: %s", res.Flatten())
	}
	artifacts, ok := body["artifacts"].(map[string]any)
	if !ok {
		t.Fatal("no raw evidence")
	}
	for name, want := range map[string][]byte{"source-assessment.json": source, "flow-01.response-body.bin": original, "flow-01.request-body.bin": requestBody} {
		meta, ok := artifacts[name].(map[string]any)
		if !ok {
			t.Fatalf("missing %s: %s", name, res.Flatten())
		}
		data, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(meta["path"].(string))))
		sum := sha256.Sum256(want)
		if err != nil || !bytes.Equal(data, want) || meta["sha256"] != hex.EncodeToString(sum[:]) {
			t.Fatalf("raw bytes/hash lost for %s", name)
		}
	}
	sourceAfter, _ := os.ReadFile(filepath.Join(work, "original", "assessment.json"))
	if !bytes.Equal(sourceAfter, source) {
		t.Fatal("modified original client assessment")
	}
	t.Run("platform attribution", func(t *testing.T) {
		for _, platform := range []string{"ios", "wechat-miniapp"} {
			report["platform"] = platform
			report["device_id"] = "fixture-udid"
			report["session_id"] = "fixture-session"
			report["bundle_id"] = "org.example.fixture"
			report["device_verified"] = true
			report["app_id"] = "wx0123456789abcdef"
			report["app_id_verified"] = true
			saveReport()
			result, linked := call(ctx)
			key, want := "device_id", "fixture-udid"
			if platform == "wechat-miniapp" {
				key, want = "app_id", "wx0123456789abcdef"
			}
			if result.IsError || linked["source_platform"] != platform || linked[key] != want || linked["identity"] != "role-A" || linked["identity_verified"] != false {
				t.Errorf("runtime attribution lost: %s", result.Flatten())
			}
		}
		report["platform"] = "android"
		saveReport()
	})
	firstDir := body["evidence_dir"]
	res, body = call(ctx)
	if res.IsError || body["evidence_dir"] == firstDir {
		t.Fatalf("repeated association overwrote evidence: %s", res.Flatten())
	}
	for _, c := range []struct {
		name    string
		change  func()
		restore func()
	}{
		{"cross task", func() { report["task_id"] = taskID + 1; saveReport() }, func() { report["task_id"] = taskID; saveReport() }},
		{"outside task directory", func() { args["assessment_file"] = "../assessment.json" }, func() { args["assessment_file"] = "original/assessment.json" }},
		{"wrong target", func() { args["target_origin"] = "https://other.local" }, func() { args["target_origin"] = "https://evidence.local" }},
		{"before client operation", func() {
			report["observed_at"] = now.Add(time.Second).Format(time.RFC3339Nano)
			report["completed_at"] = now.Add(2 * time.Second).Format(time.RFC3339Nano)
			saveReport()
		}, func() {
			report["observed_at"] = now.Add(-time.Second).Format(time.RFC3339Nano)
			report["completed_at"] = now.Add(time.Second).Format(time.RFC3339Nano)
			saveReport()
		}},
		{"after client operation", func() {
			report["observed_at"] = now.Add(-2 * time.Second).Format(time.RFC3339Nano)
			report["completed_at"] = now.Add(-time.Second).Format(time.RFC3339Nano)
			saveReport()
		}, func() {
			report["observed_at"] = now.Add(-time.Second).Format(time.RFC3339Nano)
			report["completed_at"] = now.Add(time.Second).Format(time.RFC3339Nano)
			saveReport()
		}},
		{"origin includes path", func() { args["target_origin"] = "https://evidence.local/private" }, func() { args["target_origin"] = "https://evidence.local" }},
		{"unclosed window", func() { delete(report, "completed_at"); saveReport() }, func() { report["completed_at"] = now.Add(time.Second).Format(time.RFC3339Nano); saveReport() }},
		{"not runtime evidence", func() { report["mode"] = "package"; saveReport() }, func() { report["mode"] = "workflow"; saveReport() }},
		{"unknown record", func() { args["traffic_ids"] = []string{"absent"} }, func() { args["traffic_ids"] = []string{"client-flow"} }},
		{"duplicate records", func() { args["traffic_ids"] = []string{"client-flow", "client-flow"} }, func() { args["traffic_ids"] = []string{"client-flow"} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.change()
			defer c.restore()
			result, b := call(ctx)
			if !result.IsError || b["capture_complete"] == true {
				t.Fatalf("accepted invalid association: %s", result.Flatten())
			}
		})
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	res, _ = call(cancelled)
	if !res.IsError {
		t.Fatal("cancelled association succeeded")
	}
	t.Run("partial copy retains successful evidence", func(t *testing.T) {
		args["traffic_ids"] = []string{"client-flow", "missing-flow"}
		defer func() { args["traffic_ids"] = []string{"client-flow"} }()
		result, linked := call(ctx)
		flows, ok := linked["flows"].([]any)
		if !result.IsError || linked["state"] != "partial" || linked["capture_complete"] != false || !ok || len(flows) != 1 {
			t.Fatalf("failed exchange reported as complete: %s", result.Flatten())
		}
	})
	t.Run("oversized body stays incomplete", func(t *testing.T) {
		seedServerEvidenceFlow(t, s, "large-flow", bytes.Repeat([]byte{65}, 8*1024*1024+1))
		if _, err := s.m.traffic.DB().Exec(`UPDATE exchanges SET ts=?,url='https://evidence.local/large' WHERE id='large-flow'`, now.Unix()); err != nil {
			t.Fatal(err)
		}
		args["traffic_ids"] = []string{"large-flow"}
		defer func() { args["traffic_ids"] = []string{"client-flow"} }()
		result, linked := call(ctx)
		if !result.IsError || linked["state"] != "partial" || linked["capture_complete"] != false {
			t.Fatalf("oversized evidence counted as complete: %s", result.Flatten())
		}
	})
	// Copying must survive deletion of the capture store's originals.
	if _, err := s.m.traffic.DeleteHost("evidence.local"); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(work, fmt.Sprint(firstDir), "*.bin"))
	if err != nil || len(files) != 2 {
		t.Fatal("snapshot lost after capture deletion", files, err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "response-body.bin") {
			data, _ := os.ReadFile(name)
			if !bytes.Equal(data, original) {
				t.Fatal("snapshot invalidated by source deletion")
			}
		}
	}
}
