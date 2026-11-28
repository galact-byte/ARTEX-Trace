package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

func TestImportedCaptureAssociatesWithTaskWithoutInventingWorkflowOrFinding(t *testing.T) {
	store, err := traffic.Open(t.TempDir(), ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	req := []byte("GET /home HTTP/1.1\r\nHost: example.test\r\n\r\n")
	resp := []byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	raw, _ := json.Marshal(map[string]any{"time_ms": int64(1795774800123), "host": "example.test", "port": 443, "tls": true, "request": req, "response": resp})
	imported, err := store.ImportCapture(context.Background(), bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	tc := &actool.ToolContext{WorkingDir: t.TempDir()}
	tool := ClientTrafficEvidenceTool(store)
	args := map[string]any{"capture_source_sha256": imported.SourceSHA256, "target_origin": "https://example.test", "traffic_ids": imported.TrafficIDs}
	result, report := androidCall(t, tool, tc, args)
	if result.IsError {
		t.Fatal(result.Flatten())
	}
	if report["source_platform"] != "external-capture" || report["source_sha256"] != imported.SourceSHA256 || report["capture_complete"] != false || report["identity_verified"] != false || report["association_verified"] != false || report["verification"] != "unverified" {
		t.Fatalf("overstated imported evidence: %+v", report)
	}
	dir := filepath.Join(tc.WorkingDir, report["evidence_dir"].(string))
	for name, want := range map[string][]byte{"flow-01.request-body.bin": {}, "flow-01.response-body.bin": []byte("ok")} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("raw artifact %s differs: %v", name, err)
		}
	}
	summary, err := os.ReadFile(filepath.Join(dir, "summary.md"))
	if err != nil || !bytes.Contains(summary, []byte(imported.SourceSHA256)) || !bytes.Contains(summary, []byte("非漏洞")) {
		t.Fatal("task-readable summary missing", err)
	}
	args["capture_source_sha256"] = "a" + imported.SourceSHA256[1:]
	result, _ = androidCall(t, tool, tc, args)
	if !result.IsError {
		t.Fatal("unrelated source hash accepted")
	}
	args["capture_source_sha256"] = imported.SourceSHA256
	args["assessment_file"] = "fabricated/assessment.json"
	result, _ = androidCall(t, tool, tc, args)
	if !result.IsError {
		t.Fatal("runtime workflow and offline source conflated")
	}
	delete(args, "assessment_file")
	args["target_origin"] = "https://other.test"
	result, _ = androidCall(t, tool, tc, args)
	if !result.IsError {
		t.Fatal("cross-origin import accepted")
	}
}
