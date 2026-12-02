package assessment

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildProducesExecutableChecksForEachObject(t *testing.T) {
	for _, tc := range []struct {
		kind, target, tool string
	}{
		{"web", "https://example.test/account", ""},
		{"server", "192.0.2.10:443", "inspect_server"},
		{"android", `E:\samples\demo.apk`, "inspect_android"},
		{"ios", `E:\samples\demo.ipa`, "inspect_ios"},
		{"miniapp", `E:\samples\miniapp`, "inspect_miniapp"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			plan, err := Build(Input{Kind: tc.kind, Target: "  " + tc.target + "  "})
			if err != nil {
				t.Fatal(err)
			}
			if plan.Target != tc.target || plan.Kind != tc.kind || plan.Version != 1 {
				t.Fatalf("incorrect normalized plan: %+v", plan)
			}
			if len(plan.Checks) < 3 || len(plan.Preparations) == 0 || !strings.Contains(plan.Description, tc.target) || plan.Goal == "" {
				t.Fatalf("plan lacks actionable checks, preparation, or target: %+v", plan)
			}
			seen := map[string]bool{}
			for _, check := range plan.Checks {
				if check.ID == "" || seen[check.ID] || check.Title == "" || !strings.Contains(check.Instruction, tc.target) {
					t.Fatalf("invalid check: %+v", check)
				}
				seen[check.ID] = true
				if !strings.Contains(check.Instruction, "未执行") || !strings.Contains(check.Instruction, "证据") {
					t.Fatalf("check permits silent omissions or evidence-free completion: %+v", check)
				}
			}
			if tc.tool != "" && !strings.Contains(strings.Join(plan.Tools, ","), tc.tool) {
				t.Fatalf("missing existing native tool %q: %v", tc.tool, plan.Tools)
			}
			encoded, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			var restored Plan
			if err := json.Unmarshal(encoded, &restored); err != nil || restored.Checks[0].Instruction != plan.Checks[0].Instruction {
				t.Fatalf("plan snapshot cannot survive restart: %v", err)
			}
		})
	}
}

func TestBuildRejectsInvalidTargetsBeforeTaskCreation(t *testing.T) {
	for _, tc := range []struct{ kind, target string }{
		{"unknown", "https://example.test"},
		{"web", ""},
		{"web", "example.test"},
		{"web", "file:///E:/data"},
		{"web", "https://user:password@example.test"},
		{"web", "https:///missing-host"},
		{"web", "https://example.test:0"},
		{"web", "https://example.test:99999"},
		{"server", "host; shutdown"},
		{"server", "host/path"},
		{"server", "host:abc"},
		{"server", "host:0"},
		{"server", "host:65536"},
		{"android", `E:\samples\demo.exe`},
		{"ios", `E:\samples\demo.apk`},
		{"miniapp", "project\nother"},
		{"miniapp", "\x00project"},
		{"miniapp", strings.Repeat("x", 2049)},
	} {
		t.Run(tc.kind+"/"+tc.target[:min(len(tc.target), 40)], func(t *testing.T) {
			if _, err := Build(Input{Kind: tc.kind, Target: tc.target}); err == nil {
				t.Fatalf("accepted invalid %s target %q", tc.kind, tc.target)
			}
		})
	}
}

func TestBuildAcceptsCommonServerAndArtifactTargets(t *testing.T) {
	for _, tc := range []struct{ kind, target string }{
		{"server", "example.test"},
		{"server", "localhost:8443"},
		{"server", "2001:db8::1"},
		{"server", "[2001:db8::1]:443"},
		{"server", "https://example.test:8443"},
		{"android", `E:\测试样本\Release App.APK`},
		{"ios", `E:/测试样本/App.IPA`},
		{"miniapp", `E:/测试样本/project.wxapkg`},
	} {
		if _, err := Build(Input{Kind: tc.kind, Target: tc.target}); err != nil {
			t.Errorf("rejected %s %q: %v", tc.kind, tc.target, err)
		}
	}
}

func TestExecutionStatusDoesNotTurnCompletionIntoSecurityPass(t *testing.T) {
	for _, tc := range []struct {
		state       string
		results     int
		code, label string
	}{
		{"open", 0, "waiting", "待执行"},
		{"running", 2, "running", "执行中"},
		{"paused", 1, "paused", "已暂停"},
		{"blocked", 0, "blocked", "执行受阻"},
		{"done", 0, "unrecorded", "已结束，无工具记录"},
		{"done", 2, "recorded", "已结束，有工具记录"},
		{"deleted", 1, "skipped", "已移除，未计入覆盖"},
		{"unexpected", 99, "unknown", "状态未知"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			status := ExecutionStatus(tc.state, tc.results)
			if status.Code != tc.code || status.Label != tc.label {
				t.Fatalf("status = %+v; want %s / %s", status, tc.code, tc.label)
			}
			if strings.Contains(status.Label, "通过") || strings.Contains(status.Label, "安全") {
				t.Fatalf("execution metadata was mistaken for a security verdict: %+v", status)
			}
		})
	}
}
