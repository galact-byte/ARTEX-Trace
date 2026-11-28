package agent

import (
	"archive/zip"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
)

func iosFixture(t *testing.T) (actool.CoreTool, *actool.ToolContext) {
	t.Helper()
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	for _, tool := range ts.WorkerTools() {
		if tool.Name() == "inspect_ios" {
			return tool, &actool.ToolContext{WorkingDir: t.TempDir()}
		}
	}
	t.Fatal("iOS package and independent Appium environment are missing")
	return nil, nil
}

func iosInput(endpoint string, steps []map[string]any) map[string]any {
	return map[string]any{"mode": "workflow", "endpoint": endpoint, "session_id": "fixture-session", "device_id": "fixture-udid", "bundle_id": "org.example.fixture", "identity": "reader", "steps": steps}
}

func TestIOSPackageReadsOriginalIPAWithoutUnpackingUserFiles(t *testing.T) {
	tool, tc := iosFixture(t)
	path := filepath.Join(t.TempDir(), "fixture.ipa")
	f, _ := os.Create(path)
	w := zip.NewWriter(f)
	entry, _ := w.Create("Payload/Fixture.app/Info.plist")
	entry.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.fixture</string><key>CFBundleVersion</key><string>7</string><key>NSAppTransportSecurity</key><dict><key>NSAllowsArbitraryLoads</key><true/></dict></dict></plist>`))
	entry, _ = w.Create("Payload/Fixture.app/Fixture")
	entry.Write([]byte("fixture native binary"))
	w.Close()
	f.Close()
	original, _ := os.ReadFile(path)
	res, b := androidCall(t, tool, tc, map[string]any{"mode": "package", "package_file": path})
	if res.IsError || b["verification"] != "unverified" {
		t.Fatal(res.Flatten())
	}
	p := b["package"].(map[string]any)
	if p["bundle_id"] != "org.example.fixture" || p["entry_count"] != float64(2) || p["sha256"] == "" {
		t.Fatalf("IPA identity lost: %s", res.Flatten())
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(original) {
		t.Fatal("original IPA changed")
	}
	if _, err := os.Stat(filepath.Join(tc.WorkingDir, "Payload")); !os.IsNotExist(err) {
		t.Fatal("IPA was extracted into the task directory")
	}
	if b["artifacts"].(map[string]any)["Info.plist"] == nil {
		t.Fatal("original plist not preserved")
	}
}

func TestIOSWorkflowUsesExistingSessionAndRetainsDeviceIdentity(t *testing.T) {
	tool, tc := iosFixture(t)
	var mu sync.Mutex
	paths := []string{}
	launch := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/wd/hub/session/fixture-session/appium/capabilities":
			json.NewEncoder(w).Encode(map[string]any{"value": map[string]any{"capabilities": map[string]any{"platformName": "iOS", "appium:automationName": "XCUITest", "appium:udid": "fixture-udid", "appium:bundleId": "org.example.fixture"}}})
		case "/wd/hub/session/fixture-session/execute/sync":
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			args := b["args"].([]any)
			launch = b["script"] == "mobile: launchApp" && args[0].(map[string]any)["bundleId"] == "org.example.fixture"
			json.NewEncoder(w).Encode(map[string]any{"value": nil})
		case "/wd/hub/session/fixture-session/screenshot":
			json.NewEncoder(w).Encode(map[string]any{"value": base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfixture"))})
		case "/wd/hub/session/fixture-session/source":
			json.NewEncoder(w).Encode(map[string]any{"value": "<App><Button name=\"Fixture\"/></App>"})
		default:
			w.WriteHeader(404)
			json.NewEncoder(w).Encode(map[string]any{"value": map[string]any{"error": "unknown command"}})
		}
	}))
	defer server.Close()
	res, b := androidCall(t, tool, tc, iosInput(server.URL+"/wd/hub", []map[string]any{{"action": "launch"}, {"action": "screenshot"}, {"action": "source"}}))
	if res.IsError || b["device_id"] != "fixture-udid" || b["identity"] != "reader" || b["identity_verified"] != false || b["capture_complete"] != false || !launch {
		t.Fatalf("device/session attribution incorrect: %s", res.Flatten())
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range paths {
		if strings.HasPrefix(path, "DELETE ") || path == "POST /wd/hub/session" {
			t.Fatalf("existing user session recreated or destroyed: %v", paths)
		}
	}
	if b["artifacts"].(map[string]any)["step-02.png"] == nil {
		t.Fatal("PNG evidence missing")
	}
}

func TestIOSWorkflowRejectsMismatchedDeviceBeforeLaunching(t *testing.T) {
	tool, tc := iosFixture(t)
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts++
		}
		json.NewEncoder(w).Encode(map[string]any{"value": map[string]any{"capabilities": map[string]any{"platformName": "iOS", "appium:udid": "another-device", "appium:bundleId": "org.example.fixture"}}})
	}))
	defer server.Close()
	res, b := androidCall(t, tool, tc, iosInput(server.URL, []map[string]any{{"action": "launch"}}))
	if !res.IsError || posts != 0 || b["state"] != "partial" {
		t.Fatalf("wrong device accepted: %s", res.Flatten())
	}
}

func TestIOSWorkflowDoesNotFollowRedirectOrHideProtocolErrors(t *testing.T) {
	for _, mode := range []string{"redirect", "protocol"} {
		t.Run(mode, func(t *testing.T) {
			tool, tc := iosFixture(t)
			reached := false
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
			defer target.Close()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "redirect" {
					http.Redirect(w, r, target.URL, 307)
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"value": map[string]any{"error": "invalid session id", "message": "fixture expired"}})
			}))
			defer server.Close()
			res, b := androidCall(t, tool, tc, iosInput(server.URL, []map[string]any{{"action": "source"}}))
			if !res.IsError || reached || b["artifacts"] == nil {
				t.Fatalf("protocol error or redirect mishandled: %s", res.Flatten())
			}
		})
	}
}

func TestIOSMissingEnvironmentAndTimeoutRemainExplicit(t *testing.T) {
	tool, tc := iosFixture(t)
	res, b := androidCall(t, tool, tc, map[string]any{"mode": "session"})
	if !res.IsError || b["state"] != "unavailable" || b["requires"] == nil {
		t.Fatal(res.Flatten())
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	input := iosInput(server.URL, []map[string]any{{"action": "source"}})
	input["timeout_seconds"] = 1
	start := time.Now()
	res, b = androidCall(t, tool, tc, input)
	if !res.IsError || b["state"] != "timed_out" || time.Since(start) > 4*time.Second {
		t.Fatalf("timeout not propagated: %s", res.Flatten())
	}
}

func TestIOSInvalidEndpointOrStepDoesNotReachServer(t *testing.T) {
	tool, tc := iosFixture(t)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer server.Close()
	for _, input := range []map[string]any{
		iosInput(server.URL+"?secret=do-not-forward", []map[string]any{{"action": "source"}}),
		iosInput(server.URL, []map[string]any{{"action": "clearApp"}}),
		iosInput(server.URL, []map[string]any{{"action": "tap", "x": -1, "y": 0}}),
	} {
		raw, _ := json.Marshal(input)
		res, err := tool.Call(context.Background(), raw, tc)
		if err != nil || !res.IsError {
			t.Fatalf("invalid request accepted: %v", input)
		}
	}
	if calls != 0 {
		t.Fatal("invalid input reached Appium")
	}
}
