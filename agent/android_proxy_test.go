package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAndroidTemporaryProxyRestoresSettingsOnSuccessAndStepFailure(t *testing.T) {
	tool, tc := androidFixture(t)
	statePath := filepath.Join(t.TempDir(), "proxy.json")
	t.Setenv("ARTEX_ANDROID_PROXY_STATE", statePath)
	before := map[string]string{"http_proxy": "previous.local:8888", "global_http_proxy_host": "previous.local", "global_http_proxy_port": "8888", "global_http_proxy_exclusion_list": "localhost,*.internal"}
	for _, fail := range []string{"", "input tap"} {
		t.Run("failure="+fail, func(t *testing.T) {
			data, _ := json.Marshal(before)
			if err := os.WriteFile(statePath, data, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ARTEX_ANDROID_FAIL", fail)
			res, b := androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "authorized-test", "proxy_address": "127.0.0.1:37981", "proxy_change_approved": true, "steps": []map[string]any{{"action": "tap", "x": 1, "y": 2}}})
			if res.IsError != (fail != "") || b["proxy_restored"] != true || b["capture_complete"] != false {
				t.Fatalf("incorrect proxy lifecycle: %s", res.Flatten())
			}
			after := map[string]string{}
			data, _ = os.ReadFile(statePath)
			if err := json.Unmarshal(data, &after); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("proxy settings changed: before=%v after=%v", before, after)
			}
			raw, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
			text := string(raw)
			for _, want := range []string{`"settings","put","global","http_proxy","127.0.0.1:37981"`, `"reverse","--no-rebind","tcp:37981","tcp:37981"`, `"reverse","--remove","tcp:37981"`} {
				if !strings.Contains(text, want) {
					t.Errorf("missing lifecycle command %s", want)
				}
			}
		})
	}
}

func TestAndroidTemporaryProxyRestoresAfterWorkflowTimeout(t *testing.T) {
	tool, tc := androidFixture(t)
	statePath := filepath.Join(t.TempDir(), "proxy.json")
	t.Setenv("ARTEX_ANDROID_PROXY_STATE", statePath)
	t.Setenv("ARTEX_ANDROID_SLOW", "input tap")
	before := map[string]string{"http_proxy": "previous.local:8888", "global_http_proxy_host": "previous.local", "global_http_proxy_port": "8888"}
	raw, _ := json.Marshal(before)
	if err := os.WriteFile(statePath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	res, report := androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "proxy_address": "127.0.0.1:37981", "proxy_change_approved": true, "timeout_seconds": 3, "steps": []map[string]any{{"action": "tap", "x": 1, "y": 2}, {"action": "screenshot"}}})
	if !res.IsError || report["state"] != "timed_out" {
		t.Fatalf("workflow timeout was not reported: %s", res.Flatten())
	}
	commands, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	mutated := strings.Contains(string(commands), `"reverse","--no-rebind"`) || strings.Contains(string(commands), `"settings","put"`)
	if mutated && (report["proxy_restored"] != true || !reflect.DeepEqual(report["proxy_before"], report["proxy_after"])) {
		t.Fatalf("timed out workflow did not restore its original proxy: %s", res.Flatten())
	}
	if strings.Contains(string(commands), "screencap") {
		t.Fatalf("workflow continued after timeout: %s", commands)
	}
	after := map[string]string{}
	raw, _ = os.ReadFile(statePath)
	if err := json.Unmarshal(raw, &after); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("timeout left device proxy settings changed: %s err=%v", raw, err)
	}
}

func androidCancelOnFile(t *testing.T, path, text string) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			raw, _ := os.ReadFile(path)
			if strings.Contains(string(raw), text) {
				cancel()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	return ctx
}

func TestAndroidTemporaryProxyRestoresReverseWhenCreateIsCancelled(t *testing.T) {
	tool, tc := androidFixture(t)
	statePath := filepath.Join(t.TempDir(), "proxy.json")
	reversePath := filepath.Join(t.TempDir(), "reverse.txt")
	t.Setenv("ARTEX_ANDROID_PROXY_STATE", statePath)
	t.Setenv("ARTEX_ANDROID_REVERSE_STATE", reversePath)
	t.Setenv("ARTEX_ANDROID_SLOW", "reverse --no-rebind")
	before := map[string]string{"http_proxy": "previous.local:8888", "global_http_proxy_host": "previous.local", "global_http_proxy_port": "8888"}
	raw, _ := json.Marshal(before)
	if err := os.WriteFile(statePath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx := androidCancelOnFile(t, reversePath, "emulator-5554 tcp:37981 tcp:37981")
	res, report := androidCallContext(t, ctx, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "proxy_address": "127.0.0.1:37981", "proxy_change_approved": true, "steps": []map[string]any{{"action": "screenshot"}}})
	if !res.IsError || report["state"] != "cancelled" || report["proxy_restored"] != true {
		t.Errorf("cancelled reverse creation was not rolled back: %s", res.Flatten())
	}
	if raw, err := os.ReadFile(reversePath); !os.IsNotExist(err) {
		t.Errorf("cancelled reverse creation left a mapping: %q err=%v", raw, err)
	}
	after := map[string]string{}
	raw, _ = os.ReadFile(statePath)
	if err := json.Unmarshal(raw, &after); err != nil || !reflect.DeepEqual(before, after) {
		t.Errorf("cancelled reverse creation changed proxy settings: %s err=%v", raw, err)
	}
	commands, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	if strings.Contains(string(commands), "screencap") {
		t.Fatal("workflow continued after cancelled reverse creation")
	}
}

func TestAndroidTemporaryProxyPreservesDifferentReverseAfterCancelledCreate(t *testing.T) {
	tool, tc := androidFixture(t)
	statePath := filepath.Join(t.TempDir(), "proxy.json")
	reversePath := filepath.Join(t.TempDir(), "reverse.txt")
	const other = "emulator-5554 tcp:37981 tcp:12345\n"
	t.Setenv("ARTEX_ANDROID_PROXY_STATE", statePath)
	t.Setenv("ARTEX_ANDROID_REVERSE_STATE", reversePath)
	t.Setenv("ARTEX_ANDROID_REVERSE_CREATED", other)
	t.Setenv("ARTEX_ANDROID_SLOW", "reverse --no-rebind")
	if err := os.WriteFile(statePath, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := androidCancelOnFile(t, reversePath, other)
	res, report := androidCallContext(t, ctx, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "proxy_address": "127.0.0.1:37981", "proxy_change_approved": true, "steps": []map[string]any{{"action": "screenshot"}}})
	if !res.IsError || report["state"] != "cancelled" || report["proxy_restored"] != false || report["proxy_restore_error"] == nil {
		t.Errorf("different reverse mapping was reported as restored: %s", res.Flatten())
	}
	if raw, err := os.ReadFile(reversePath); err != nil || string(raw) != other {
		t.Errorf("different reverse mapping was changed: %q err=%v", raw, err)
	}
	commands, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	if strings.Contains(string(commands), `"reverse","--remove"`) || strings.Contains(string(commands), "screencap") {
		t.Fatalf("workflow removed a different mapping or continued: %s", commands)
	}
}

func TestAndroidTemporaryProxyRestoresAfterStepCancellation(t *testing.T) {
	tool, tc := androidFixture(t)
	statePath := filepath.Join(t.TempDir(), "proxy.json")
	reversePath := filepath.Join(t.TempDir(), "reverse.txt")
	t.Setenv("ARTEX_ANDROID_PROXY_STATE", statePath)
	t.Setenv("ARTEX_ANDROID_REVERSE_STATE", reversePath)
	t.Setenv("ARTEX_ANDROID_SLOW", "input tap")
	before := map[string]string{"http_proxy": "previous.local:8888"}
	raw, _ := json.Marshal(before)
	if err := os.WriteFile(statePath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx := androidCancelOnFile(t, os.Getenv("ARTEX_ANDROID_ARGV"), `"input","tap"`)
	res, report := androidCallContext(t, ctx, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "proxy_address": "127.0.0.1:37981", "proxy_change_approved": true, "steps": []map[string]any{{"action": "tap", "x": 1, "y": 2}, {"action": "screenshot"}}})
	if !res.IsError || report["state"] != "cancelled" || report["proxy_restored"] != true || !reflect.DeepEqual(report["proxy_before"], report["proxy_after"]) {
		t.Errorf("cancelled step did not restore the proxy: %s", res.Flatten())
	}
	if raw, err := os.ReadFile(reversePath); !os.IsNotExist(err) {
		t.Errorf("cancelled step left a reverse mapping: %q err=%v", raw, err)
	}
	after := map[string]string{}
	raw, _ = os.ReadFile(statePath)
	if err := json.Unmarshal(raw, &after); err != nil || !reflect.DeepEqual(before, after) {
		t.Errorf("cancelled step changed proxy settings: %s err=%v", raw, err)
	}
	commands, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	if strings.Contains(string(commands), "screencap") {
		t.Fatal("workflow continued after cancelled step")
	}
}

func TestAndroidTemporaryProxyReportsCleanupFailure(t *testing.T) {
	tool, tc := androidFixture(t)
	t.Setenv("ARTEX_ANDROID_PROXY_STATE", filepath.Join(t.TempDir(), "proxy.json"))
	t.Setenv("ARTEX_ANDROID_FAIL", "reverse --remove")
	res, report := androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "proxy_address": "127.0.0.1:37981", "proxy_change_approved": true, "steps": []map[string]any{{"action": "tap", "x": 1, "y": 2}}})
	if !res.IsError || report["proxy_restored"] != false || report["proxy_restore_error"] == nil {
		t.Fatalf("failed reverse cleanup was reported as restored: %s", res.Flatten())
	}
	if report["state"] == "observed" {
		t.Fatal("cleanup failure was reported as a successful workflow")
	}
}

func TestAndroidProxyRejectsMissingApprovalAndUnsafeValuesBeforeExecution(t *testing.T) {
	tool, tc := androidFixture(t)
	for _, c := range []struct {
		address  string
		approved bool
		mode     string
	}{
		{"127.0.0.1:37981", false, "workflow"}, {"127.0.0.1:37981;id", true, "workflow"}, {"user@127.0.0.1:37981", true, "workflow"}, {"127.0.0.1:0", true, "workflow"}, {"127.0.0.1:70000", true, "workflow"}, {"127.0.0.1:37981", true, "devices"},
	} {
		res, _ := androidCall(t, tool, tc, map[string]any{"mode": c.mode, "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "proxy_address": c.address, "proxy_change_approved": c.approved, "steps": []map[string]any{{"action": "screenshot"}}})
		if !res.IsError {
			t.Errorf("accepted unsafe proxy input: %+v", c)
		}
	}
	if _, err := os.Stat(os.Getenv("ARTEX_ANDROID_ARGV")); !os.IsNotExist(err) {
		t.Fatal("invalid proxy input started a process")
	}
}

func TestAndroidProxyRefusesPACOrExistingReverseAndDetectsDeniedWrite(t *testing.T) {
	tool, tc := androidFixture(t)
	statePath := filepath.Join(t.TempDir(), "proxy.json")
	t.Setenv("ARTEX_ANDROID_PROXY_STATE", statePath)
	for _, c := range []struct {
		name            string
		settings        map[string]string
		reverse, denied string
	}{
		{"PAC", map[string]string{"global_proxy_pac_url": "https://proxy.local/config.pac"}, "", ""},
		{"existing reverse", map[string]string{}, "emulator-5554 tcp:37981 tcp:12345\n", ""},
		{"denied write", map[string]string{}, "", "1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			before, _ := json.Marshal(c.settings)
			os.WriteFile(statePath, before, 0600)
			os.Remove(os.Getenv("ARTEX_ANDROID_ARGV"))
			t.Setenv("ARTEX_ANDROID_REVERSE_LIST", c.reverse)
			t.Setenv("ARTEX_ANDROID_PROXY_DENIED", c.denied)
			res, _ := androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "proxy_address": "127.0.0.1:37981", "proxy_change_approved": true, "steps": []map[string]any{{"action": "tap", "x": 1, "y": 2}}})
			if !res.IsError {
				t.Fatalf("unsafe preparation counted as success: %s", res.Flatten())
			}
			after, _ := os.ReadFile(statePath)
			if string(after) != string(before) {
				t.Fatalf("modified existing settings: %s -> %s", before, after)
			}
			raw, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
			if strings.Contains(string(raw), `"input","tap"`) {
				t.Fatal("workflow continued after failed proxy setup")
			}
		})
	}
}

func TestAndroidOpenURLIsQuotedAndRestrictedToHTTP(t *testing.T) {
	tool, tc := androidFixture(t)
	res, _ := androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "steps": []map[string]any{{"action": "open_url", "url": "http://fixture.local/path?q=a&b=1;echo$HOME"}}})
	if res.IsError {
		t.Fatalf("HTTP navigation unavailable: %s", res.Flatten())
	}
	raw, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	if !strings.Contains(string(raw), `"-d","'http://fixture.local/path?q=a\u0026b=1;echo$HOME'","-p","org.example.fixture"`) {
		t.Fatalf("URL not shell-quoted/app-bound: %s", raw)
	}
	for _, url := range []string{"file:///sdcard/private", "intent://fixture", "https://user:password@fixture.local/", "http://fixture.local/\n"} {
		res, _ = androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "steps": []map[string]any{{"action": "open_url", "url": url}}})
		if !res.IsError {
			t.Errorf("accepted unsafe URL: %q", url)
		}
	}
}
