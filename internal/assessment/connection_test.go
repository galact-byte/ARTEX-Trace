package assessment

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestConnectionInputsChangeExecutableChecks(t *testing.T) {
	for _, tc := range []struct{ name, input, check, tool, fragment string }{
		{"server ports", `{"kind":"server","target":"192.0.2.1","options":{"ports":[8080,8443]}}`, "entry", "inspect_server", `"ports":"8080,8443"`},
		{"android automatic emulator", `{"kind":"android","target":"E:/app.apk","options":{"mode":"emulator"}}`, "device", "inspect_android", `"mode":"app"`},
		{"android selected emulator", `{"kind":"android","target":"E:/app.apk","options":{"mode":"emulator","serial":"emulator-5554"}}`, "device", "inspect_android", `"serial":"emulator-5554"`},
		{"android device", `{"kind":"android","target":"E:/app.apk","options":{"mode":"workflow","serial":"emulator-5554","package_id":"test.example.app","identity":"test-account"}}`, "device", "inspect_android", `"serial":"emulator-5554"`},
		{"ios session", `{"kind":"ios","target":"E:/app.ipa","options":{"mode":"workflow","endpoint":"http://127.0.0.1:4723","session_id":"session-1","device_id":"device-1","package_id":"test.example.app","identity":"test-account"}}`, "session", "inspect_ios", `"session_id":"session-1"`},
		{"miniapp workflow", `{"kind":"miniapp","target":"E:/miniapp","options":{"mode":"workflow","endpoint":"ws://127.0.0.1:9420","app_id":"wx1234567890abcdef","paths":["/pages/index/index"],"identity":"test-account"}}`, "workflow", "inspect_miniapp", `"action":"navigate"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var in Input
			if err := json.Unmarshal([]byte(tc.input), &in); err != nil {
				t.Fatal(err)
			}
			plan, err := Build(in)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(plan)
			if !strings.Contains(string(raw), `"options"`) {
				t.Fatalf("connection discarded: %s", raw)
			}
			for _, c := range plan.Checks {
				if c.ID == tc.check {
					var snapshot struct {
						Calls map[string]json.RawMessage `json:"calls"`
					}
					if err := json.Unmarshal(raw, &snapshot); err != nil {
						t.Fatal(err)
					}
					encoded := snapshot.Calls[c.ID]
					if !strings.Contains(string(encoded), `"tool":"`+tc.tool+`"`) || !strings.Contains(string(encoded), tc.fragment) {
						t.Fatalf("missing concrete native invocation: %s", encoded)
					}
					return
				}
			}
			t.Fatalf("missing selected check %s", tc.check)
		})
	}
}

func TestStaticAppPlansDoNotQueueUnselectedDeviceOperations(t *testing.T) {
	for _, kind := range []string{"android", "ios", "miniapp"} {
		target := "E:/project"
		if kind == "android" {
			target = "E:/app.apk"
		}
		if kind == "ios" {
			target = "E:/app.ipa"
		}
		p, err := Build(Input{Kind: kind, Target: target})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range p.Checks {
			if c.ID == "device" || c.ID == "session" || c.ID == "workflow" {
				t.Fatalf("%s static plan queues device operation: %+v", kind, c)
			}
		}
	}
}

func TestConnectionRejectsIncompleteOrOutOfScopeInputs(t *testing.T) {
	for _, raw := range []string{
		`{"kind":"server","target":"192.0.2.1","options":{"ports":[0]}}`,
		`{"kind":"server","target":"192.0.2.1:443","options":{"ports":[80]}}`,
		`{"kind":"server","target":"192.0.2.1","options":{"ports":[65536]}}`,
		`{"kind":"android","target":"E:/app.apk","options":{"mode":"workflow"}}`,
		`{"kind":"android","target":"E:/app.apk","options":{"mode":"static","serial":"unexpected-device"}}`,
		`{"kind":"ios","target":"E:/app.ipa","options":{"mode":"workflow","endpoint":"http://user:secret@host:4723"}}`,
		`{"kind":"miniapp","target":"E:/miniapp","options":{"mode":"workflow","endpoint":"ws://localhost:9420","app_id":"not-an-appid"}}`,
		`{"kind":"web","target":"https://example.test","options":{"paths":["https://different.test/"]}}`,
		`{"kind":"web","target":"https://example.test","options":{"paths":["//different.test/"]}}`,
		`{"kind":"web","target":"https://example.test","options":{"serial":"stale-android-option"}}`,
		`{"kind":"ios","target":"E:/app.ipa","options":{"mode":"emulator"}}`,
		`{"kind":"android","target":"E:/app.apk","options":{"mode":"emulator","serial":"bad;command"}}`,
		`{"kind":"android","target":"E:/app.apk","options":{"mode":"emulator","package_id":"another.app"}}`,
	} {
		var in Input
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			t.Fatal(err)
		}
		if _, err := Build(in); err == nil {
			t.Errorf("accepted invalid connection: %s", raw)
		}
	}
}
