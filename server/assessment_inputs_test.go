package server

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func assessmentProject(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "example.com")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"project.config.json": `{"appid":"wx1234567890abcdef","miniprogramRoot":"src/"}`, "src/app.json": `{"pages":["pages/index/index","pages/profile/index"]}`} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestAssessmentDesktopMiniappPreparationDoesNotRequireAnArchive(t *testing.T) {
	s, _, req := trafficEvidenceServer(t)
	profile := assessmentProfile(t, s)
	t.Setenv("ARTEX_MINIAPP_BURP_JAR", filepath.Join(t.TempDir(), "missing.jar"))
	w := req("POST", "/api/assessments/prepare", fmt.Sprintf(`{"kind":"miniapp","target":"快递100","options":{"mode":"desktop","domains":["m.kuaidi100.com","m.kuaidihelp.com"],"capture_seconds":10,"capture_consent":true},"llm_profile_ids":[%d]}`, profile))
	if w.Code != 200 {
		t.Fatalf("desktop preparation rejected: %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "本机输入文件") || strings.Contains(body, "绝对路径") || !strings.Contains(body, "本机小程序采集环境") || !strings.Contains(body, `"can_create":false`) {
		t.Fatalf("desktop mode must check its runtime, not a nonexistent archive: %s", body)
	}
}

func TestAssessmentLocalPreparationReadsProjectAndRejectsBrokenInputs(t *testing.T) {
	s, _, req := trafficEvidenceServer(t)
	profile := assessmentProfile(t, s)
	root := assessmentProject(t)
	path, _ := json.Marshal(root)
	body := fmt.Sprintf(`{"kind":"miniapp","target":%s,"llm_profile_ids":[%d]}`, path, profile)
	w := req("POST", "/api/assessments/prepare", body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"app_id":"wx1234567890abcdef"`) || !strings.Contains(w.Body.String(), `"pages":["pages/index/index","pages/profile/index"]`) {
		t.Fatalf("no parsed project: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"can_create":true`) {
		t.Fatalf("valid project unavailable: %s", w.Body.String())
	}
	if err := os.WriteFile(filepath.Join(root, "src", "app.json"), []byte(`{"pages":`), 0600); err != nil {
		t.Fatal(err)
	}
	w = req("POST", "/api/assessments/prepare", body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"can_create":false`) {
		t.Fatalf("broken config passed: %d %s", w.Code, w.Body.String())
	}
	w = req("POST", "/api/tasks", fmt.Sprintf(`{"assessment":{"kind":"miniapp","target":%s},"llm_profile_ids":[%d]}`, path, profile))
	if w.Code != 400 {
		t.Fatalf("create bypassed actual input check: %d %s", w.Code, w.Body.String())
	}
	missing := req("POST", "/api/assessments/prepare", fmt.Sprintf(`{"kind":"android","target":"E:/does-not-exist-fixture.apk","llm_profile_ids":[%d]}`, profile))
	if missing.Code != 200 || !strings.Contains(missing.Body.String(), `"can_create":false`) {
		t.Fatalf("missing APK passed: %d %s", missing.Code, missing.Body.String())
	}
}

func TestAssessmentMiniappPreparationChecksAutomatorWithoutLoadingIt(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node.js is required for the module resolution integration test")
	}
	s, _, req := trafficEvidenceServer(t)
	profile := assessmentProfile(t, s)
	root := assessmentProject(t)
	module := filepath.Join(t.TempDir(), "automator.cjs")
	// Resolving a dependency must not load it or connect to a developer session.
	if err := os.WriteFile(module, []byte(`throw new Error("preparation must not execute the module")`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, module            string
		workflow, ready, noNode bool
	}{
		{"missing module blocks workflow", module + ".missing", true, false, false},
		{"resolvable module is not loaded", module, true, true, false},
		{"missing Node blocks workflow", module, true, false, true},
		{"source mode needs no automator", module + ".missing", false, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("ARTEX_MINIPROGRAM_AUTOMATOR_MODULE", test.module)
			if test.noNode {
				t.Setenv("PATH", t.TempDir())
			}
			input := map[string]any{"kind": "miniapp", "target": root, "llm_profile_ids": []int64{profile}}
			if test.workflow {
				input["options"] = map[string]any{"mode": "workflow", "identity": "test-user", "app_id": "wx1234567890abcdef", "endpoint": "ws://127.0.0.1:9", "paths": []string{"/pages/index/index"}}
			}
			body, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			w := req("POST", "/api/assessments/prepare", string(body))
			var result assessmentPreparation
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
				t.Fatalf("prepare=%d %s", w.Code, w.Body.String())
			}
			if result.CanCreate != test.ready {
				t.Fatalf("can_create=%v, want %v: %s", result.CanCreate, test.ready, w.Body.String())
			}
			if test.workflow {
				found := false
				for _, check := range result.Configuration {
					if check.Title == "miniprogram-automator 模块" {
						found = true
						if check.Ready != test.ready {
							t.Fatalf("module check=%+v", check)
						}
					}
				}
				if !found {
					t.Fatalf("missing module dependency check: %s", w.Body.String())
				}
			}
			if !test.ready {
				create, _ := json.Marshal(map[string]any{"assessment": map[string]any{"kind": "miniapp", "target": root, "options": input["options"]}, "llm_profile_ids": []int64{profile}})
				w = req("POST", "/api/tasks", string(create))
				if w.Code != 400 || !strings.Contains(w.Body.String(), "miniprogram-automator") {
					t.Fatalf("create bypassed missing dependency: %d %s", w.Code, w.Body.String())
				}
			}
		})
	}
}

func TestAssessmentExistingAndroidPackageReadiness(t *testing.T) {
	apk := os.Getenv("ARTEX_TEST_EXISTING_APK")
	if apk == "" {
		t.Skip("requires an explicitly provided existing APK; no installation or device access")
	}
	before, err := os.ReadFile(apk)
	if err != nil {
		t.Fatal(err)
	}
	s, _, req := trafficEvidenceServer(t)
	profile := assessmentProfile(t, s)
	body, _ := json.Marshal(map[string]any{"kind": "android", "target": apk, "llm_profile_ids": []int64{profile}})
	w := req("POST", "/api/assessments/prepare", string(body))
	var result assessmentPreparation
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatalf("prepare=%d %s", w.Code, w.Body.String())
	}
	if result.Artifact == nil || result.Artifact.Format != "archive-manifest-only" {
		t.Fatalf("existing APK structure was not read: %s", w.Body.String())
	}
	_, dependencyErr := exec.LookPath("aapt2")
	if result.CanCreate != (dependencyErr == nil) {
		t.Fatalf("APK readiness does not reflect actual aapt2 availability: %s", w.Body.String())
	}
	after, err := os.ReadFile(apk)
	if err != nil || string(before) != string(after) {
		t.Fatal("existing APK changed", err)
	}
	t.Logf("APK=%s entries=%d bytes=%d aapt2_available=%v can_create=%v; archive structure only, not native metadata analysis", apk, result.Artifact.EntryCount, result.Artifact.Bytes, dependencyErr == nil, result.CanCreate)
}

func TestAssessmentConnectionPersistsInActualIntentAndDoesNotLeakAcrossTasks(t *testing.T) {
	s, _, req := trafficEvidenceServer(t)
	profile := assessmentProfile(t, s)
	for _, path := range []string{"/orders", "/profile"} {
		w := req("POST", "/api/tasks", fmt.Sprintf(`{"assessment":{"kind":"web","target":"https://example.test","options":{"paths":[%q]}},"llm_profile_ids":[%d]}`, path, profile))
		if w.Code != 201 {
			t.Fatalf("create=%d %s", w.Code, w.Body.String())
		}
		var task struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &task); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.m.DeleteTask(task.ID, DeleteTaskOptions{}) })
		var summary string
		if err := s.m.pg.QueryRow(`SELECT n.payload->>'summary' FROM exploration_nodes n JOIN tasks t ON n.exploration_id=t.exploration_id WHERE t.id=$1 AND n.kind='intent' AND n.payload->>'assessment_check_id'='entry'`, task.ID).Scan(&summary); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(summary, path) {
			t.Fatalf("path discarded before execution: %s", summary)
		}
		other := "/profile"
		if path == other {
			other = "/orders"
		}
		if strings.Contains(summary, other) {
			t.Fatalf("another task's path leaked: %s", summary)
		}
		w = req("GET", "/api/tasks/"+task.ID+"/assessment", "")
		if !strings.Contains(w.Body.String(), `"paths":["`+path+`"]`) {
			t.Fatalf("inputs not persisted: %s", w.Body.String())
		}
	}
}

func TestAssessmentConnectionBrowserWorkflowUsesDerivedVisibleTool(t *testing.T) {
	s, _, req := trafficEvidenceServer(t)
	profile := assessmentProfile(t, s)
	m := &db.MCPServer{Name: "browser-fixture", Transport: "http", URL: "http://127.0.0.1:9/mcp", Enabled: true}
	id, err := s.m.pg.SaveMCP(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.m.pg.SaveMCPTools(id, []db.MCPTool{{Name: "mcp__browser-fixture__browser_run_code"}}); err != nil {
		t.Fatal(err)
	}
	worker, err := s.m.pg.GetAgentByKey("worker")
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"kind":"web","target":"https://example.test","options":{"mode":"workflow","identity":"test-user","paths":["/orders"]},"llm_profile_ids":[%d]}`, profile)
	blocked := req("POST", "/api/assessments/prepare", body)
	if !strings.Contains(blocked.Body.String(), `"can_create":false`) {
		t.Fatal("invisible MCP passed", blocked.Body.String())
	}
	if err := s.m.pg.SetAgentVisibilityKind(worker.ID, "mcp", []int64{id}); err != nil {
		t.Fatal(err)
	}
	prepared := req("POST", "/api/assessments/prepare", body)
	if prepared.Code != 200 || !strings.Contains(prepared.Body.String(), `"can_create":true`) || !strings.Contains(prepared.Body.String(), `mcp__browser-fixture__inspect_web_flow`) {
		t.Fatalf("derived workflow missing: %d %s", prepared.Code, prepared.Body.String())
	}
}

func TestAssessmentArtifactChecksReadArchiveNotExtension(t *testing.T) {
	s, _, req := trafficEvidenceServer(t)
	profile := assessmentProfile(t, s)
	path := filepath.Join(t.TempDir(), "fake.apk")
	if err := os.WriteFile(path, []byte("not an APK"), 0600); err != nil {
		t.Fatal(err)
	}
	input := func() string {
		raw, _ := json.Marshal(path)
		return fmt.Sprintf(`{"kind":"android","target":%s,"llm_profile_ids":[%d]}`, raw, profile)
	}
	w := req("POST", "/api/assessments/prepare", input())
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"can_create":false`) {
		t.Fatalf("renamed text passed: %d %s", w.Code, w.Body.String())
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	entry, err := z.Create("AndroidManifest.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = entry.Write([]byte("fixture-manifest-not-a-real-app"))
	if err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	w = req("POST", "/api/assessments/prepare", input())
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"entry_count":1`) || !strings.Contains(w.Body.String(), `"manifest":"AndroidManifest.xml"`) {
		t.Fatalf("no real archive inspection: %d %s", w.Code, w.Body.String())
	}
}
