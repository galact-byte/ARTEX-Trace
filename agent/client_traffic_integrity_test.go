package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

func TestClientTrafficChecksRecordedBodyIntegrity(t *testing.T) {
	ctx := WithRunInfo(context.Background(), RunInfo{TaskID: 42, IntentID: 7})
	tc := &actool.ToolContext{WorkingDir: t.TempDir()}
	source, err := newClientEvidence(ctx, tc, 42, "android")
	if err != nil {
		t.Fatal(err)
	}
	observed, err := time.Parse(time.RFC3339Nano, source.report["observed_at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	source.report["mode"] = "workflow"
	source.report["identity"] = "reader"
	if _, err := source.finish(); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "traffic")
	store, err := traffic.Open(root, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for _, test := range []struct {
		name           string
		requestLength  int
		responseLength int
		blob           string
		wantError      bool
	}{
		{"inline-valid", 7, 8, "", false},
		{"request-truncated", 8, 8, "", true},
		{"request-extra", 6, 8, "", true},
		{"response-truncated", 7, 9, "", true},
		{"response-extra", 7, 7, "", true},
		{"negative-length", -1, 8, "", true},
		{"blob-valid", 7, 8, "valid", false},
		{"blob-same-length-tamper", 7, 8, "tamper", true},
		{"blob-missing", 7, 8, "missing", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := store.DB().Exec(`INSERT OR REPLACE INTO exchanges(id,ts,host,method,url_template,url,status,content_type,req_len,resp_len,path)
VALUES('integrity-flow',?,'fixture.invalid','POST','/api/me','https://fixture.invalid/api/me',200,'application/json',?,?,'')`, observed.Unix(), test.requestLength, test.responseLength)
			if err != nil {
				t.Fatal(err)
			}
			var blobHash any
			if test.blob != "" {
				sum := sha256.Sum256([]byte("response"))
				hash := hex.EncodeToString(sum[:])
				blobHash = hash
				path := filepath.Join(root, "_blobs", "sha256", hash[:2], hash+".bin")
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if test.blob == "missing" {
					if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
				} else {
					body := []byte("response")
					if test.blob == "tamper" {
						body = []byte("RESPONSE")
					}
					if err := os.WriteFile(path, body, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			_, err = store.DB().Exec(`INSERT OR REPLACE INTO exchange_bodies(id,req_head,resp_head,req_body,resp_body,resp_blob)
VALUES('integrity-flow','POST /api/me HTTP/1.1','HTTP/1.1 200 OK',?,?,?)`, []byte("request"), []byte("response"), blobHash)
			if err != nil {
				t.Fatal(err)
			}
			result, linked := androidCall(t, ClientTrafficEvidenceTool(store), tc, map[string]any{
				"assessment_file": filepath.Base(source.dir) + "/assessment.json", "target_origin": "https://fixture.invalid", "traffic_ids": []string{"integrity-flow"},
			})
			if result.IsError != test.wantError {
				t.Fatalf("body integrity decision mismatch: %s", result.Flatten())
			}
			if test.wantError && len(linked["flows"].([]any)) != 0 {
				t.Fatal("corrupt flow was published as successfully associated")
			}
			if linked["identity_verified"] != false || linked["association_verified"] != false || linked["capture_complete"] != false {
				t.Fatal("body integrity must not promote device/account attribution or complete capture")
			}
		})
	}
}
