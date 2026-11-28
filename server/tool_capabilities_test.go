package server

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

func TestToolCatalogDoesNotClaimDeclaredProgramsAreExecutable(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	tool := &db.Tool{Key: "missing-runtime-fixture", Kind: "shell", Description: "Declared local CLI", Enabled: true, Agents: []string{"worker"}, Schema: json.RawMessage(`{}`), Exec: json.RawMessage(`{}`)}
	if err := s.m.pg.CreateCustomTool(tool); err != nil {
		t.Fatal(err)
	}
	defer s.m.pg.DeleteCustomTool(tool.Key)
	response := request("GET", "/api/tools", "")
	var body struct {
		Tools []struct {
			Key     string                                  `json:"key"`
			Runtime struct{ Origin, Status, Reason string } `json:"runtime"`
		} `json:"tools"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &body) != nil {
		t.Fatalf("catalog response: %d %s", response.Code, response.Body)
	}
	found := false
	for _, item := range body.Tools {
		if item.Key == tool.Key {
			found = true
			if item.Runtime.Origin != "external" || item.Runtime.Status != "unverified" || item.Runtime.Reason == "" {
				t.Errorf("declaration must be explicitly unverified: %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("custom shell declaration missing from catalog")
	}
	t.Setenv("AGENT_CORE_DISABLE_INTERACTIVE_SHELL", "1")
	resolved := agent.ToolResolve(context.Background(), "worker", []actool.CoreTool{actool.NewBash()})
	for _, item := range resolved {
		if item.Name() == "Bash" {
			if strings.Contains(item.Description(), "以下工具已安装") || !strings.Contains(item.Description(), "未验证") {
				t.Errorf("model must not mistake declarations for live probes: %s", item.Description())
			}
			return
		}
	}
	t.Fatal("Bash disappeared from resolved tools")
}

func TestRuntimeProbeRequiresSuccessfulRecognizableVersion(t *testing.T) {
	command := "sh"
	args := func(script string) []string { return []string{"-c", script} }
	if runtime.GOOS == "windows" {
		command = os.Getenv("COMSPEC")
		if command == "" {
			command = "cmd.exe"
		}
		args = func(script string) []string { return []string{"/d", "/c", script} }
	}
	for _, tc := range []struct{ name, script, want string }{
		{"version", "echo Python 3.12.1", "verified"},
		{"nonzero", "exit 9", "unusable"},
		{"wrong-output", "echo unrelated-program", "unusable"},
		{"stderr", "echo Python 3.12.1 >&2", "verified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := probeRuntime(context.Background(), runtimeSpec{"fixture", []string{command}, args(tc.script), `(?m)^Python 3\.`})
			if got.Status != tc.want || got.Path == "" || got.CheckedAt == "" || got.Scope != "executable_version_only" {
				t.Fatalf("version probe: %+v", got)
			}
		})
	}
	t.Run("missing", func(t *testing.T) {
		got := probeRuntime(context.Background(), runtimeSpec{"missing", []string{"artex-no-such-runtime-73e947"}, nil, "version"})
		if got.Status != "missing" || got.Path != "" {
			t.Fatalf("missing runtime: %+v", got)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		got := probeRuntime(ctx, runtimeSpec{"fixture", []string{command}, args("echo Python 3.12.1"), "Python"})
		if got.Status != "cancelled" || got.Path != "" {
			t.Fatalf("cancelled probe executed: %+v", got)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		command, args := "sleep", []string{"5"}
		if runtime.GOOS == "windows" {
			command, args = "powershell.exe", []string{"-NoProfile", "-NonInteractive", "-Command", "Start-Sleep -Seconds 5"}
		}
		if _, err := exec.LookPath(command); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		got := probeRuntime(context.Background(), runtimeSpec{"fixture", []string{command}, args, "version"})
		if got.Status != "timeout" || time.Since(start) > 4*time.Second {
			t.Fatalf("unbounded probe: %+v elapsed %s", got, time.Since(start))
		}
	})
	t.Run("bounded-output", func(t *testing.T) {
		var output runtimeOutput
		input := strings.Repeat("x", 16000)
		if n, err := output.Write([]byte(input)); err != nil || n != len(input) || output.Len() != 8192 {
			t.Fatalf("output limit: n=%d len=%d err=%v", n, output.Len(), err)
		}
		if n, err := output.Write([]byte(input)); err != nil || n != len(input) || output.Len() != 8192 {
			t.Fatalf("drain after limit: n=%d len=%d err=%v", n, output.Len(), err)
		}
	})
}

func TestRuntimeCatalogClassifiesHandlersWithoutClaimingRemoteConnectivity(t *testing.T) {
	nativeKey := agent.BuiltinToolSeeds()[0].Key
	tools := []*db.Tool{
		{Key: nativeKey, System: true, Enabled: true},
		{Key: "http-fixture", Kind: "http", Enabled: true},
		{Key: nativeKey, System: false, Kind: "shell", Enabled: true},
		{Key: "disabled", Kind: "command", Enabled: false},
	}
	got := catalogCapabilities(tools)
	for i, want := range []struct{ origin, status string }{{"native", "provided"}, {"remote", "unverified"}, {"external", "unverified"}, {"external", "disabled"}} {
		if got[i].Runtime.Origin != want.origin || got[i].Runtime.Status != want.status || got[i].Runtime.Reason == "" {
			t.Errorf("tool %d: %+v", i, got[i].Runtime)
		}
	}
}

func TestRuntimeCheckHonorsConfiguredInterpreterWithoutFallback(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	previous, exists, err := s.m.pg.GetSetting(settingPythonInterp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if exists {
			if err := s.m.pg.SetSetting(settingPythonInterp, previous); err != nil {
				t.Error(err)
			}
		} else if _, err := s.m.pg.Exec("DELETE FROM settings WHERE key=$1", settingPythonInterp); err != nil {
			t.Error(err)
		}
	})
	if err := s.m.pg.SetSetting(settingPythonInterp, "artex-no-such-python-interpreter-c153"); err != nil {
		t.Fatal(err)
	}
	response := request("POST", "/api/tools/runtime-check", `{"runtime":"python"}`)
	var got toolRuntime
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &got) != nil || got.Status != "missing" || got.Path != "" {
		t.Fatalf("invalid configured interpreter must not borrow PATH Python: %d %s", response.Code, response.Body)
	}
	want := "verified"
	if _, err := exec.LookPath("node"); err != nil {
		want = "missing"
	}
	response = request("POST", "/api/tools/runtime-check", `{"runtime":"node"}`)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &got) != nil || got.Name != "node" || got.Status != want || got.Scope != "executable_version_only" {
		t.Fatalf("real local Node version check: %d %s", response.Code, response.Body)
	}
}

func TestRuntimeCheckRejectsUnlistedCommandsWithoutExecution(t *testing.T) {
	_, _, request := trafficEvidenceServer(t)
	response := request("POST", "/api/tools/runtime-check", `{"runtime":"arbitrary; echo not-allowed"}`)
	if response.Code != 400 {
		t.Fatalf("unlisted runtime must be rejected: %d %s", response.Code, response.Body)
	}
}
