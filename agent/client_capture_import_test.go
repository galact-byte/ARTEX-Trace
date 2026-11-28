package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

func captureTaskFixture(t *testing.T) (*traffic.Traffic, *actool.ToolContext, []byte) {
	t.Helper()
	store, err := traffic.Open(t.TempDir(), ":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	tc := &actool.ToolContext{WorkingDir: t.TempDir()}
	request := []byte("POST /session HTTP/1.1\r\nHost: example.test\r\nContent-Length: 3\r\n\r\na=b")
	event := map[string]any{"time_ms": int64(1795774800123), "host": "example.test", "port": 443, "tls": true, "request": request}
	incomplete, _ := json.Marshal(event)
	event["response"] = []byte("HTTP/1.1 401 Unauthorized\r\nContent-Length: 6\r\n\r\ndenied")
	complete, _ := json.Marshal(event)
	raw := append(append(incomplete, '\n'), complete...)
	if err := os.WriteFile(filepath.Join(tc.WorkingDir, "capture.ndjson"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return store, tc, raw
}

func TestCaptureTaskImportAndAssociatePreserveSourceWithoutManualUpload(t *testing.T) {
	store, tc, original := captureTaskFixture(t)
	tool := ClientCaptureImportTool(store)
	hash := fmt.Sprintf("%x", sha256.Sum256(original))
	args := map[string]any{"capture_file": "capture.ndjson", "expected_sha256": hash}
	result, report := androidCall(t, tool, tc, args)
	if result.IsError {
		t.Fatal(result.Flatten())
	}
	imported := report["import"].(map[string]any)
	if imported["source_sha256"] != hash || imported["records"] != float64(2) || imported["imported"] != float64(1) || imported["incomplete"] != float64(1) || report["capture_complete"] != false || report["identity_verified"] != false || report["verification"] != "unverified" {
		t.Fatalf("incorrect task import: %s", result.Flatten())
	}
	receipt, err := os.ReadFile(filepath.Join(tc.WorkingDir, report["evidence_dir"].(string), "import-receipt.json"))
	if err != nil || !bytes.Contains(receipt, []byte(hash)) {
		t.Fatal("missing import receipt", err)
	}
	ids := imported["traffic_ids"].([]any)
	associated, linked := androidCall(t, ClientTrafficEvidenceTool(store), tc, map[string]any{"capture_source_sha256": hash, "target_origin": "https://example.test", "traffic_ids": ids})
	if associated.IsError || linked["capture_complete"] != false || linked["identity_verified"] != false || linked["association_verified"] != false {
		t.Fatal(associated.Flatten())
	}
	dir := filepath.Join(tc.WorkingDir, linked["evidence_dir"].(string))
	for name, want := range map[string][]byte{"flow-01.request-body.bin": []byte("a=b"), "flow-01.response-body.bin": []byte("denied")} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %v %q", name, err, got)
		}
	}
	duplicate, repeated := androidCall(t, tool, tc, args)
	if duplicate.IsError || repeated["import"].(map[string]any)["existing"] != float64(1) || repeated["import"].(map[string]any)["imported"] != float64(0) {
		t.Fatal(duplicate.Flatten())
	}
	after, err := os.ReadFile(filepath.Join(tc.WorkingDir, "capture.ndjson"))
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("original capture changed", err)
	}
}

func TestCaptureTaskImportRejectsInvalidSourceBeforeWritingTraffic(t *testing.T) {
	for _, kind := range []string{"outside", "absolute", "backslash", "directory", "bad-hash", "wrong-hash", "malformed", "oversize", "cancelled", "no-task", "nil-store", "closed-store", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			store, tc, _ := captureTaskFixture(t)
			args := map[string]any{"capture_file": "capture.ndjson"}
			ctx := WithRunInfo(context.Background(), RunInfo{TaskID: 42})
			target := store
			switch kind {
			case "outside":
				args["capture_file"] = "../outside.ndjson"
			case "absolute":
				args["capture_file"] = filepath.Join(tc.WorkingDir, "capture.ndjson")
			case "backslash":
				args["capture_file"] = "sub\\capture.ndjson"
			case "directory":
				args["capture_file"] = "."
			case "bad-hash":
				args["expected_sha256"] = "invalid"
			case "wrong-hash":
				args["expected_sha256"] = fmt.Sprintf("%064d", 0)
			case "malformed":
				os.WriteFile(filepath.Join(tc.WorkingDir, "capture.ndjson"), []byte("{broken"), 0600)
			case "oversize":
				f, err := os.OpenFile(filepath.Join(tc.WorkingDir, "capture.ndjson"), os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				err = f.Truncate(traffic.MaxCaptureImportBytes + 1)
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "no-task":
				ctx = context.Background()
			case "nil-store":
				target = nil
			case "closed-store":
				store.Close()
			case "symlink":
				externalDir := t.TempDir()
				if err := os.WriteFile(filepath.Join(externalDir, "external.ndjson"), []byte("private"), 0600); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(tc.WorkingDir, "link")
				if runtime.GOOS == "windows" {
					output, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.FromSlash(link), filepath.FromSlash(externalDir)).CombinedOutput()
					if err != nil {
						t.Fatalf("create task-local junction: %v\n%s", err, output)
					}
				} else if err := os.Symlink(externalDir, link); err != nil {
					t.Fatal(err)
				}
				args["capture_file"] = "link/external.ndjson"
			}
			raw, _ := json.Marshal(args)
			result, err := ClientCaptureImportTool(target).Call(ctx, raw, tc)
			if err != nil || !result.IsError {
				t.Fatalf("invalid %s accepted: %v %s", kind, err, result.Flatten())
			}
			if kind != "closed-store" {
				var count int
				if err := store.DB().QueryRow("SELECT COUNT(*) FROM exchanges").Scan(&count); err != nil || count != 0 {
					t.Fatalf("failed import left %d exchanges: %v", count, err)
				}
			}
		})
	}
}
