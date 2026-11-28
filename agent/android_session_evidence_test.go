package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

func checkAndroGoatSessionEvidence(t *testing.T, ctx context.Context, tc *actool.ToolContext, store *traffic.Traffic, sessions map[string]map[string]any, ids []string, nonce, origin, prefix string) {
	t.Helper()
	for _, role := range []string{"reader", "admin"} {
		var sessionIDs []string
		originals := map[string][][]byte{}
		err := store.ReadEvidence(ctx, ids, func(flow traffic.EvidenceExchange) error {
			if flow.URL != origin+prefix+"page/"+role && !strings.Contains(flow.ReqHead, "artex_session="+nonce+"-"+role) {
				return nil
			}
			request, err := io.ReadAll(flow.Request)
			if err != nil {
				return err
			}
			response, err := io.ReadAll(flow.Response)
			if err != nil {
				return err
			}
			if strings.HasSuffix(flow.URL, "/account") && flow.Status == 200 {
				var claim struct{ Subject, Role string }
				if err := json.Unmarshal(response, &claim); err != nil || claim.Subject != "fixture-"+role || claim.Role != role {
					t.Fatalf("recorded server account differs from the actual session: %q: %v", response, err)
				}
			}
			sessionIDs = append(sessionIDs, flow.ID)
			originals[flow.ID] = [][]byte{[]byte(flow.ReqHead), []byte(flow.RespHead), request, response}
			return nil
		})
		if err != nil || len(sessionIDs) != 6 {
			t.Fatalf("role %s: expected exactly six original App exchanges, got %d: %v", role, len(sessionIDs), err)
		}
		input, _ := json.Marshal(map[string]any{"assessment_file": filepath.ToSlash(filepath.Join(sessions[role]["evidence_dir"].(string), "assessment.json")), "target_origin": origin, "traffic_ids": sessionIDs})
		result, err := ClientTrafficEvidenceTool(store).Call(ctx, input, tc)
		if err != nil || result.IsError {
			t.Fatalf("role %s: valid session evidence was rejected: %v %s", role, err, result.Flatten())
		}
		var report map[string]any
		if err := json.Unmarshal([]byte(result.Flatten()), &report); err != nil {
			t.Fatal(err)
		}
		if report["identity_verified"] != false || report["association_verified"] != false || report["capture_complete"] != false {
			t.Fatal("fixture server verification must not imply generic UID/account attribution")
		}
		flows := report["flows"].([]any)
		if len(flows) != len(sessionIDs) {
			t.Fatal("association omitted session exchanges")
		}
		for _, item := range flows {
			flow := item.(map[string]any)
			stem := filepath.Join(tc.WorkingDir, report["evidence_dir"].(string), flow["artifact_stem"].(string))
			for index, suffix := range []string{".request-head.txt", ".response-head.txt", ".request-body.bin", ".response-body.bin"} {
				data, err := os.ReadFile(stem + suffix)
				if err != nil || !bytes.Equal(data, originals[flow["traffic_id"].(string)][index]) {
					t.Fatalf("role %s: associated %s differs from original recording: %v", role, suffix, err)
				}
			}
		}
		t.Logf("role=%s original_request_response_parts=%d association=%s", role, len(flows)*4, report["evidence_dir"])
	}
}
