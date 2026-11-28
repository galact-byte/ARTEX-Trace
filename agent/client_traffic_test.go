package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

func TestClientTrafficConsumesActualInspectionReports(t *testing.T) {
	for _, platform := range []string{"android", "ios", "wechat-miniapp"} {
		t.Run(platform, func(t *testing.T) {
			var tool actool.CoreTool
			var tc *actool.ToolContext
			var input map[string]any
			key, want := "serial", "emulator-5554"
			switch platform {
			case "android":
				tool, tc = androidFixture(t)
				input = map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "reader", "steps": []map[string]any{{"action": "screenshot"}}}
			case "ios":
				tool, tc = iosFixture(t)
				local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.URL.Path == "/session/fixture-session/appium/capabilities" {
						json.NewEncoder(w).Encode(map[string]any{"value": map[string]any{"capabilities": map[string]any{"platformName": "iOS", "appium:automationName": "XCUITest", "appium:udid": "fixture-udid", "appium:bundleId": "org.example.fixture"}}})
						return
					}
					if r.URL.Path == "/session/fixture-session/source" {
						json.NewEncoder(w).Encode(map[string]any{"value": "<App/>"})
						return
					}
					t.Errorf("unexpected Appium request: %s", r.URL.Path)
					http.Error(w, "unexpected request", 404)
				}))
				defer local.Close()
				input = iosInput(local.URL, []map[string]any{{"action": "source"}})
				key, want = "device_id", "fixture-udid"
			case "wechat-miniapp":
				tool, tc = miniappFixture(t)
				setupMiniappSDK(t)
				input = miniappInput()
				key, want = "app_id", "wx0123456789abcdef"
			}
			result, report := androidCall(t, tool, tc, input)
			if result.IsError {
				t.Fatal(result.Flatten())
			}
			observed, err := time.Parse(time.RFC3339Nano, report["observed_at"].(string))
			if err != nil {
				t.Fatal(err)
			}
			store, err := traffic.Open(filepath.Join(t.TempDir(), "traffic"), "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			_, err = store.DB().Exec(`INSERT INTO exchanges(id,ts,host,method,url_template,url,status,content_type,req_len,resp_len,path) VALUES('fixture-flow',?,'fixture.invalid','GET','/api/me','https://fixture.invalid/api/me',200,'application/json',0,2,'')`, observed.Unix())
			if err != nil {
				t.Fatal(err)
			}
			_, err = store.DB().Exec(`INSERT INTO exchange_bodies(id,req_head,resp_head,req_body,resp_body) VALUES('fixture-flow','GET /api/me HTTP/1.1','HTTP/1.1 200 OK',?,?)`, []byte{}, []byte("{}"))
			if err != nil {
				t.Fatal(err)
			}
			association := ClientTrafficEvidenceTool(store)
			result, linked := androidCall(t, association, tc, map[string]any{"assessment_file": report["evidence_dir"].(string) + "/assessment.json", "target_origin": "https://fixture.invalid:443", "traffic_ids": []string{"fixture-flow"}})
			if result.IsError || linked[key] != want || linked["source_platform"] != platform || linked["identity"] != "reader" || linked["identity_verified"] != false || linked["association_verified"] != false || linked["capture_complete"] != false {
				t.Fatalf("real inspection report contract broken: %s", result.Flatten())
			}
			raw, _ := json.Marshal(map[string]any{"assessment_file": report["evidence_dir"].(string) + "/assessment.json", "target_origin": "https://fixture.invalid", "traffic_ids": []string{"fixture-flow"}})
			missingContext, err := association.Call(context.Background(), raw, tc)
			if err != nil || !missingContext.IsError {
				t.Fatal("association accepted a chat without task ownership", err)
			}
		})
	}
}
