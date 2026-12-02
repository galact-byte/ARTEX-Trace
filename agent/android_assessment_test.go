package agent

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
)

func init() {
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if os.Getenv("ARTEX_ANDROID_HELPER") != "1" || (name != "adb" && name != "aapt2") {
		return
	}
	args, _ := json.Marshal(os.Args[1:])
	f, _ := os.OpenFile(os.Getenv("ARTEX_ANDROID_ARGV"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if f != nil {
		fmt.Fprintln(f, string(args))
		f.Close()
	}
	joined := strings.Join(os.Args[1:], " ")
	if statePath := os.Getenv("ARTEX_ANDROID_REVERSE_STATE"); statePath != "" {
		switch {
		case strings.Contains(joined, "reverse --no-rebind"):
			created := os.Getenv("ARTEX_ANDROID_REVERSE_CREATED")
			if created == "" {
				created = "emulator-5554 tcp:37981 tcp:37981\n"
			}
			if err := os.WriteFile(statePath, []byte(created), 0600); err != nil {
				os.Exit(1)
			}
		case strings.Contains(joined, "reverse --remove"):
			_ = os.Remove(statePath)
		case strings.Contains(joined, "reverse --list"):
			raw, _ := os.ReadFile(statePath)
			fmt.Print(string(raw))
			os.Exit(0)
		}
	}
	if match := os.Getenv("ARTEX_ANDROID_SLOW"); match != "" && strings.Contains(joined, match) {
		time.Sleep(10 * time.Second)
	}
	if match := os.Getenv("ARTEX_ANDROID_FAIL"); match != "" && strings.Contains(joined, match) {
		fmt.Fprint(os.Stderr, "fixture command failed")
		os.Exit(9)
	}
	switch {
	case joined == "devices -l":
		if value, ok := os.LookupEnv("ARTEX_ANDROID_DEVICES"); ok {
			fmt.Print(value)
		} else {
			fmt.Print("List of devices attached\nemulator-5554\tdevice product:sdk model:Fixture\nusb-fixture\tunauthorized\n")
		}
	case strings.Contains(joined, "shell pm list packages"):
		if os.Getenv("ARTEX_ANDROID_INSTALLED") == "1" {
			fmt.Print("package:org.example.fixture\n")
		}
	case strings.Contains(joined, "shell pm path"):
		if os.Getenv("ARTEX_ANDROID_INSTALLED") == "1" {
			fmt.Print("package:/data/app/base.apk\n")
		} else {
			os.Exit(1)
		}
	case strings.Contains(joined, "shell sha256sum"):
		fmt.Print(os.Getenv("ARTEX_ANDROID_INSTALLED_HASH") + "  /data/app/base.apk\n")
	case len(os.Args) > 3 && os.Args[3] == "install":
		if output, ok := os.LookupEnv("ARTEX_ANDROID_INSTALL_OUTPUT"); ok {
			fmt.Print(output)
		} else {
			fmt.Print("Success\n")
		}
	case strings.Contains(joined, "get-state"):
		fmt.Print("device\n")
	case strings.Contains(joined, "shell settings "):
		statePath := os.Getenv("ARTEX_ANDROID_PROXY_STATE")
		state := map[string]string{}
		data, _ := os.ReadFile(statePath)
		_ = json.Unmarshal(data, &state)
		args := os.Args[1:]
		if len(args) < 7 {
			os.Exit(2)
		}
		action, key := args[4], args[6]
		switch action {
		case "get":
			value, exists := state[key]
			if !exists {
				value = "null"
			}
			fmt.Println(value)
		case "put", "delete":
			if os.Getenv("ARTEX_ANDROID_PROXY_DENIED") == "1" {
				fmt.Fprintln(os.Stderr, "SecurityException: fixture settings denied")
				break
			}
			if action == "delete" {
				delete(state, key)
			} else {
				state[key] = strings.Trim(args[7], "'")
			}
			data, _ = json.Marshal(state)
			_ = os.WriteFile(statePath, data, 0600)
		}
	case strings.Contains(joined, "reverse --list"):
		fmt.Print(os.Getenv("ARTEX_ANDROID_REVERSE_LIST"))
	case strings.Contains(joined, "uiautomator dump"):
		if first := os.Getenv("ARTEX_ANDROID_SOURCE_FIRST_NULL"); first != "" {
			if _, err := os.Stat(first); os.IsNotExist(err) {
				_ = os.WriteFile(first, []byte("attempted"), 0600)
				fmt.Print("ERROR: null root node returned by UiTestAutomationBridge.\n")
				os.Exit(0)
			}
		}
		if value, ok := os.LookupEnv("ARTEX_ANDROID_SOURCE"); ok {
			fmt.Print(value)
		} else if strings.Contains(joined, "exec-out uiautomator dump /proc/self/fd/1") {
			fmt.Print("<?xml version=\"1.0\"?><hierarchy rotation=\"0\"><node package=\"com.android.settings\"/></hierarchy>UI hierchary dumped to: /proc/self/fd/1\n")
		} else {
			fmt.Print("UI hierchary dumped to: /dev/tty\n")
		}
	case strings.Contains(joined, "screencap"):
		fmt.Print("\x89PNG\r\n\x1a\nfixture")
	case strings.Contains(joined, "dump badging"):
		if value, ok := os.LookupEnv("ARTEX_ANDROID_BADGING"); ok {
			fmt.Print(value)
		} else {
			fmt.Print("package: name='org.example.fixture' versionCode='1' versionName='1.0'\nuses-permission: name='android.permission.INTERNET'\nlaunchable-activity: name='org.example.fixture.MainActivity' label='' icon=''\n")
		}
	case strings.Contains(joined, "dump xmltree"):
		fmt.Print("E: manifest\n  E: application\n    A: android:debuggable(0x0101000f)=(type 0x12)0xffffffff\n")
	default:
		fmt.Print("Success\n")
	}
	os.Exit(0)
}

func androidFixture(t *testing.T) (actool.CoreTool, *actool.ToolContext) {
	t.Helper()
	var selected actool.CoreTool
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	for _, tool := range ts.WorkerTools() {
		if tool.Name() == "inspect_android" {
			selected = tool
		}
	}
	if selected == nil {
		t.Fatal("Android package and device workflows are missing from worker tools")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"adb", "aapt2"} {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(bin, name), data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("ARTEX_ANDROID_HELPER", "1")
	t.Setenv("ARTEX_ANDROID_ARGV", filepath.Join(dir, "argv.jsonl"))
	work := filepath.Join(dir, "task")
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	return selected, &actool.ToolContext{WorkingDir: work}
}

func androidCall(t *testing.T, tool actool.CoreTool, tc *actool.ToolContext, input map[string]any) (actool.Result, map[string]any) {
	t.Helper()
	return androidCallContext(t, context.Background(), tool, tc, input)
}

func androidCallContext(t *testing.T, ctx context.Context, tool actool.CoreTool, tc *actool.ToolContext, input map[string]any) (actool.Result, map[string]any) {
	t.Helper()
	data, _ := json.Marshal(input)
	result, err := tool.Call(WithRunInfo(ctx, RunInfo{TaskID: 42, IntentID: 7}), data, tc)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(result.Flatten()), &body); err != nil && !result.IsError {
		t.Fatalf("non-structured result: %s", result.Flatten())
	}
	return result, body
}

func androidAPK(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture package.apk")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for _, name := range []string{"AndroidManifest.xml", "classes.dex", "lib/arm64-v8a/libfixture.so"} {
		entry, _ := w.Create(name)
		entry.Write([]byte("fixture"))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return path
}

func TestAndroidPackageKeepsIdentityRawMetadataAndOriginalBytes(t *testing.T) {
	tool, tc := androidFixture(t)
	apk := androidAPK(t)
	original, _ := os.ReadFile(apk)
	res, b := androidCall(t, tool, tc, map[string]any{"mode": "package", "package_file": apk})
	if res.IsError || b["state"] != "observed" || b["task_id"] != float64(42) || b["intent_id"] != float64(7) || b["verification"] != "unverified" {
		t.Fatalf("incorrect package certainty or attribution: %s", res.Flatten())
	}
	p := b["package"].(map[string]any)
	sum := sha256.Sum256(original)
	if p["sha256"] != hex.EncodeToString(sum[:]) || p["package_id"] != "org.example.fixture" || p["entry_count"] != float64(3) {
		t.Fatalf("package identity lost: %s", res.Flatten())
	}
	after, _ := os.ReadFile(apk)
	if string(after) != string(original) {
		t.Fatal("original APK changed")
	}
	artifacts := b["artifacts"].(map[string]any)
	meta := artifacts["manifest"].(map[string]any)
	raw, err := os.ReadFile(filepath.Join(tc.WorkingDir, filepath.FromSlash(meta["path"].(string))))
	if err != nil || !strings.Contains(string(raw), "debuggable") {
		t.Fatalf("manifest evidence missing: %v", err)
	}
	_, b2 := androidCall(t, tool, tc, map[string]any{"mode": "package", "package_file": apk})
	if b["evidence_dir"] == b2["evidence_dir"] {
		t.Fatal("repeated run overwrites evidence")
	}
}

func TestAndroidDevicesKeepUnauthorizedSeparateAndNeverPickOneImplicitly(t *testing.T) {
	tool, tc := androidFixture(t)
	res, b := androidCall(t, tool, tc, map[string]any{"mode": "devices"})
	if res.IsError {
		t.Fatal(res.Flatten())
	}
	devices := b["devices"].([]any)
	if len(devices) != 2 || devices[0].(map[string]any)["serial"] != "emulator-5554" || devices[1].(map[string]any)["state"] != "unauthorized" {
		t.Fatalf("device states confused: %s", res.Flatten())
	}
	input := map[string]any{"mode": "workflow", "package_id": "org.example.fixture", "identity": "fixture", "steps": []map[string]any{{"action": "launch", "activity": ".MainActivity"}}}
	raw, _ := json.Marshal(input)
	res, err := tool.Call(context.Background(), raw, tc)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("workflow silently picked an unspecified device")
	}
}

func TestAndroidWorkflowBindsDeviceIdentityAndStopsAtFirstFailedStep(t *testing.T) {
	tool, tc := androidFixture(t)
	t.Setenv("ARTEX_ANDROID_FAIL", "input tap")
	res, b := androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "reader", "steps": []map[string]any{{"action": "launch", "activity": ".MainActivity"}, {"action": "tap", "x": 20, "y": 30}, {"action": "screenshot"}}})
	if !res.IsError || b["state"] != "partial" || b["serial"] != "emulator-5554" || b["identity"] != "reader" || b["capture_complete"] != false {
		t.Fatalf("failure or identity lost: %s", res.Flatten())
	}
	raw, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	if strings.Contains(string(raw), "screencap") {
		t.Fatal("workflow executed a step after failure")
	}
	if !strings.Contains(string(raw), `"-s","emulator-5554","shell","am","start","-W","-n","org.example.fixture/.MainActivity"`) {
		t.Fatalf("launch target or shell escaping incorrect: %s", raw)
	}
}

func TestAndroidInstallRefusesToReplaceAnExistingApplication(t *testing.T) {
	tool, tc := androidFixture(t)
	apk := androidAPK(t)
	t.Setenv("ARTEX_ANDROID_INSTALLED", "1")
	res, b := androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test-copy", "steps": []map[string]any{{"action": "install", "package_file": apk}}})
	if !res.IsError || b["state"] != "partial" {
		t.Fatalf("existing application not protected: %s", res.Flatten())
	}
	raw, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	if strings.Contains(string(raw), `"install"`) {
		t.Fatal("installation started despite existing app data")
	}
}

func TestAndroidInstallNewTestApplicationWithoutReplacementFlags(t *testing.T) {
	tool, tc := androidFixture(t)
	apk := androidAPK(t)
	res, b := androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "new-test-install", "steps": []map[string]any{{"action": "install", "package_file": apk}, {"action": "launch", "activity": ".MainActivity"}, {"action": "screenshot"}}})
	if res.IsError || b["state"] != "observed" {
		t.Fatal(res.Flatten())
	}
	raw, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	if !strings.Contains(string(raw), `"shell","pm","list","packages","org.example.fixture"`) || strings.Contains(string(raw), `"-r"`) {
		t.Fatalf("installation does not positively check package inventory: %s", raw)
	}
	if !strings.Contains(string(raw), `"install","--no-incremental"`) {
		t.Fatalf("emulators must use standard installation without an unsupported incremental attempt: %s", raw)
	}
	a := b["artifacts"].(map[string]any)["step-03.png"].(map[string]any)
	if _, err := os.Stat(filepath.Join(tc.WorkingDir, filepath.FromSlash(a["path"].(string)))); err != nil {
		t.Fatal(err)
	}
}

func TestAndroidInstallRecognizesRealADBOutputWithoutAcceptingFailure(t *testing.T) {
	tool, tc := androidFixture(t)
	apk := androidAPK(t)
	for _, test := range []struct {
		name, output string
		success      bool
	}{
		{"plain", "Success\n", true},
		{"streamed", "Performing Streamed Install\r\nSuccess\r\n", true},
		{"push", "Performing Push Install\nSuccess\n", true},
		{"incremental", "Performing Incremental Install\nSuccess\n", true},
		{"failure", "Failure [INSTALL_FAILED_INVALID_APK]\n", false},
		{"failure_before_success", "Failure [INSTALL_FAILED_INVALID_APK]\nSuccess\n", false},
		{"success_in_diagnostic", "Error: expected Success\n", false},
		{"extra_output", "Success\nUnexpected diagnostic\n", false},
		{"empty", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("ARTEX_ANDROID_INSTALL_OUTPUT", test.output)
			result, report := androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "install-output-control", "steps": []map[string]any{{"action": "install", "package_file": apk}, {"action": "launch", "activity": ".MainActivity"}}})
			if result.IsError == test.success {
				t.Fatalf("success=%v actual=%s", test.success, result.Flatten())
			}
			steps := report["steps"].([]any)
			if (len(steps) == 2) != test.success {
				t.Fatalf("workflow did not respect installation result: %s", result.Flatten())
			}
		})
	}
}

func TestAndroidInstallRefusesUnknownDeviceInventory(t *testing.T) {
	tool, tc := androidFixture(t)
	apk := androidAPK(t)
	t.Setenv("ARTEX_ANDROID_FAIL", "shell pm")
	res, _ := androidCall(t, tool, tc, map[string]any{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "steps": []map[string]any{{"action": "install", "package_file": apk}}})
	if !res.IsError {
		t.Fatal("failed package query was treated as absence")
	}
	raw, _ := os.ReadFile(os.Getenv("ARTEX_ANDROID_ARGV"))
	if strings.Contains(string(raw), `"install"`) {
		t.Fatal("installation ran with unknown device inventory")
	}
}

func TestAndroidRejectsCrossTaskEvidenceBeforeExecution(t *testing.T) {
	tool, tc := androidFixture(t)
	res, err := tool.Call(WithRunInfo(context.Background(), RunInfo{TaskID: 99, IntentID: 7}), json.RawMessage(`{"mode":"devices"}`), tc)
	if err != nil || !res.IsError {
		t.Fatal("tool accepted evidence under another task")
	}
	if _, err := os.Stat(os.Getenv("ARTEX_ANDROID_ARGV")); !os.IsNotExist(err) {
		t.Fatal("cross-task input executed a process")
	}
}

func TestAndroidRejectsShellSyntaxBeforeStartingProcesses(t *testing.T) {
	tool, tc := androidFixture(t)
	for _, input := range []map[string]any{
		{"mode": "workflow", "serial": "-e", "package_id": "org.example.fixture", "identity": "test", "steps": []map[string]any{{"action": "screenshot"}}},
		{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture;id", "identity": "test", "steps": []map[string]any{{"action": "screenshot"}}},
		{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "steps": []map[string]any{{"action": "shell", "text": "id"}}},
		{"mode": "workflow", "serial": "emulator-5554", "package_id": "org.example.fixture", "identity": "test", "steps": []map[string]any{{"action": "tap", "x": -1, "y": 0}}},
		{"mode": "devices", "timeout_seconds": 601},
	} {
		data, _ := json.Marshal(input)
		res, err := tool.Call(context.Background(), data, tc)
		if err != nil || !res.IsError {
			t.Fatalf("invalid input accepted %s: %v", data, err)
		}
	}
	if _, err := os.Stat(os.Getenv("ARTEX_ANDROID_ARGV")); !os.IsNotExist(err) {
		t.Fatal("invalid input reached a process")
	}
}

func TestAndroidTimeoutAndMissingToolsAreNotSuccessfulInspection(t *testing.T) {
	tool, tc := androidFixture(t)
	t.Setenv("ARTEX_ANDROID_SLOW", "devices")
	start := time.Now()
	res, b := androidCall(t, tool, tc, map[string]any{"mode": "devices", "timeout_seconds": 1})
	if !res.IsError || b["state"] != "timed_out" || b["artifacts"] == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("timeout lost control or evidence: %s", res.Flatten())
	}
	t.Setenv("PATH", t.TempDir())
	res, b = androidCall(t, tool, tc, map[string]any{"mode": "devices"})
	if !res.IsError || b["state"] != "unavailable" || b["requires"] == nil {
		t.Fatalf("missing adb looks available: %s", res.Flatten())
	}
}
