package agent

import (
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

const serverXMLFixture = `<?xml version="1.0"?><nmaprun><host><status state="up"/><address addr="192.0.2.10" addrtype="ipv4"/><ports><port protocol="tcp" portid="22"><state state="open"/><service name="ssh" product="OpenSSH" version="9.6"/></port><port protocol="tcp" portid="443"><state state="closed"/></port></ports></host><runstats><finished exit="success"/><hosts up="1" down="0" total="1"/></runstats></nmaprun>`

// Only the external CLI is replaced. Tool selection, argv construction, process
// lifetime, XML parsing, artifact persistence and result rendering remain real.
func init() {
	base := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if os.Getenv("ARTEX_SERVER_HELPER") != "1" || (base != "nmap" && base != "ssh") {
		return
	}
	args, _ := json.Marshal(os.Args[1:])
	_ = os.WriteFile(os.Getenv("ARTEX_SERVER_ARGV"), args, 0o600)
	if os.Getenv("ARTEX_SERVER_SLEEP") == "1" {
		time.Sleep(10 * time.Second)
	}
	fmt.Print(os.Getenv("ARTEX_SERVER_STDOUT"))
	fmt.Fprint(os.Stderr, os.Getenv("ARTEX_SERVER_STDERR"))
	if os.Getenv("ARTEX_SERVER_FAIL") == "1" {
		os.Exit(7)
	}
	os.Exit(0)
}

func serverAssessmentFixture(t *testing.T, name, output string) (actool.CoreTool, *actool.ToolContext) {
	t.Helper()
	var selected actool.CoreTool
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	for _, candidate := range ts.WorkerTools() {
		if candidate.Name() == "inspect_server" {
			selected = candidate
		}
	}
	if selected == nil {
		t.Fatal("worker cannot perform a structured server inspection or retain its raw evidence")
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(binDir, name)
	if runtime.GOOS == "windows" {
		helper += ".exe"
	}
	// A hard link shares the running parent image's Windows delete lock.
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helper, binary, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("ARTEX_SERVER_HELPER", "1")
	t.Setenv("ARTEX_SERVER_ARGV", filepath.Join(dir, "argv.json"))
	t.Setenv("ARTEX_SERVER_STDOUT", output)
	t.Setenv("ARTEX_SERVER_STDERR", "")
	work := filepath.Join(dir, "task")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	return selected, &actool.ToolContext{WorkingDir: work, Env: []string{"ARTEX_UNUSED=1"}}
}

func callServerAssessment(t *testing.T, tool actool.CoreTool, tc *actool.ToolContext, input map[string]any) (actool.Result, map[string]any) {
	t.Helper()
	in, _ := json.Marshal(input)
	res, err := tool.Call(WithRunInfo(context.Background(), RunInfo{TaskID: 42, IntentID: 7}), in, tc)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(res.Flatten()), &body); err != nil {
		t.Fatalf("inspection did not return structured evidence: %s", res.Flatten())
	}
	return res, body
}

func TestServerInspectionRetainsRawServicesWithoutClaimingVulnerabilities(t *testing.T) {
	tool, tc := serverAssessmentFixture(t, "nmap", serverXMLFixture)
	res, body := callServerAssessment(t, tool, tc, map[string]any{"mode": "services", "target": "192.0.2.10", "ports": "22,443"})
	if res.IsError || body["state"] != "observed" || body["verification"] != "unverified" || body["task_id"] != float64(42) || body["intent_id"] != float64(7) {
		t.Fatalf("wrong result attribution or certainty: %s", res.Flatten())
	}
	hosts := body["hosts"].([]any)
	ports := hosts[0].(map[string]any)["ports"].([]any)
	ssh := ports[0].(map[string]any)
	if len(ports) != 2 || ssh["port"] != float64(22) || ssh["state"] != "open" || ssh["service"] != "ssh" || ssh["version"] != "9.6" {
		t.Fatalf("service observations lost: %s", res.Flatten())
	}
	artifacts := body["artifacts"].(map[string]any)
	raw := artifacts["stdout"].(map[string]any)
	data, err := os.ReadFile(filepath.Join(tc.WorkingDir, filepath.FromSlash(raw["path"].(string))))
	if err != nil || string(data) != serverXMLFixture {
		t.Fatalf("raw XML not retained: %v", err)
	}
	sum := sha256.Sum256(data)
	if raw["sha256"] != hex.EncodeToString(sum[:]) {
		t.Fatal("artifact hash does not match actual evidence")
	}
	argsRaw, _ := os.ReadFile(os.Getenv("ARTEX_SERVER_ARGV"))
	var args []string
	_ = json.Unmarshal(argsRaw, &args)
	want := []string{"-sT", "-sV", "--version-light", "-Pn", "-n", "--host-timeout", "120s", "-p", "22,443", "-oX", "-", "--", "192.0.2.10"}
	if fmt.Sprint(args) != fmt.Sprint(want) {
		t.Fatalf("wrong scanner invocation: %v", args)
	}
	// A second observation must never overwrite the first run's evidence.
	_, second := callServerAssessment(t, tool, tc, map[string]any{"mode": "services", "target": "192.0.2.10", "ports": "22"})
	if body["evidence_dir"] == second["evidence_dir"] {
		t.Fatal("repeat inspection reused an existing evidence directory")
	}
}

func TestServerInspectionRejectsUnsafeInputsBeforeStartingProcesses(t *testing.T) {
	tool, tc := serverAssessmentFixture(t, "nmap", serverXMLFixture)
	for _, change := range []map[string]any{
		{"target": "-iL"}, {"target": "host;whoami"}, {"target": "https://example.test"},
		{"target": "192.0.2.0/24"}, {"ports": "22;whoami"}, {"ports": "0"}, {"ports": "65536"},
		{"ports": "90-20"}, {"timeout_seconds": -1}, {"timeout_seconds": 601}, {"mode": "shell"},
	} {
		in := map[string]any{"mode": "services", "target": "192.0.2.10", "ports": "22"}
		for k, v := range change {
			in[k] = v
		}
		raw, _ := json.Marshal(in)
		res, err := tool.Call(context.Background(), raw, tc)
		if err != nil || !res.IsError {
			t.Fatalf("unsafe input accepted: %s: %v %s", raw, err, res.Flatten())
		}
	}
	if _, err := os.Stat(os.Getenv("ARTEX_SERVER_ARGV")); !os.IsNotExist(err) {
		t.Fatal("a rejected request started a subprocess")
	}
}

func TestServerInspectionPreservesFailureAndIncompleteEvidence(t *testing.T) {
	for _, fixture := range []struct{ name, output, fail, state string }{
		{"nonzero", serverXMLFixture, "1", "failed"},
		{"broken_xml", "<nmaprun><host>", "", "incomplete"},
		{"unsuccessful_scan", `<nmaprun><runstats><finished exit="error" errormsg="permission denied"/></runstats></nmaprun>`, "", "incomplete"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			tool, tc := serverAssessmentFixture(t, "nmap", fixture.output)
			t.Setenv("ARTEX_SERVER_FAIL", fixture.fail)
			t.Setenv("ARTEX_SERVER_STDERR", "scanner diagnostic")
			res, body := callServerAssessment(t, tool, tc, map[string]any{"mode": "services", "target": "192.0.2.10", "ports": "22"})
			if !res.IsError || body["state"] != fixture.state || body["artifacts"] == nil || body["verification"] != "unverified" {
				t.Fatalf("failed scan looked successful or lost evidence: %s", res.Flatten())
			}
		})
	}
}

func TestServerInspectionTimeoutStopsTheProcessAndRetainsEvidence(t *testing.T) {
	tool, tc := serverAssessmentFixture(t, "nmap", serverXMLFixture)
	t.Setenv("ARTEX_SERVER_SLEEP", "1")
	started := time.Now()
	res, body := callServerAssessment(t, tool, tc, map[string]any{"mode": "services", "target": "192.0.2.10", "ports": "22", "timeout_seconds": 1})
	if !res.IsError || body["state"] != "timed_out" || body["artifacts"] == nil || time.Since(started) > 5*time.Second {
		t.Fatalf("timeout did not stop and retain the inspection: %s", res.Flatten())
	}
}

func TestServerInspectionSSHUsesExplicitIdentityAndStrictHostChecking(t *testing.T) {
	output := "@@ARTEX:system:0@@\nLinux fixture 6.8\n@@ARTEX:accounts:0@@\nuid=1000(test)\n@@ARTEX:ssh:1@@\npermission denied\n@@ARTEX:packages:0@@\nopenssh-server 9.6\n"
	tool, tc := serverAssessmentFixture(t, "ssh", output)
	identity := filepath.Join(t.TempDir(), "private key")
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	for _, path := range []string{identity, knownHosts} {
		if err := os.WriteFile(path, []byte("private-material-must-not-be-recorded"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	res, body := callServerAssessment(t, tool, tc, map[string]any{"mode": "host", "target": "192.0.2.10", "user": "auditor", "identity_file": identity, "known_hosts_file": knownHosts})
	if !res.IsError || body["state"] != "partial" || body["verification"] != "unverified" || !strings.Contains(res.Flatten(), "permission denied") || strings.Contains(res.Flatten(), "private-material") {
		t.Fatalf("SSH observations or certainty incorrect: %s", res.Flatten())
	}
	argsRaw, _ := os.ReadFile(os.Getenv("ARTEX_SERVER_ARGV"))
	var args []string
	_ = json.Unmarshal(argsRaw, &args)
	joined := strings.Join(args, "\n")
	for _, required := range []string{"BatchMode=yes", "StrictHostKeyChecking=yes", "IdentitiesOnly=yes", `UserKnownHostsFile="` + filepath.ToSlash(knownHosts) + `"`, "auditor@192.0.2.10", "sh -s"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("SSH safety or fixed read-only command missing %q: %v", required, args)
		}
	}
	if strings.Contains(joined, "StrictHostKeyChecking=no") || strings.Contains(joined, "accept-new") {
		t.Fatal("SSH silently changed host trust")
	}
	coverage := body["coverage"].(map[string]any)
	if len(coverage["failed"].([]any)) != 1 || len(coverage["missing"].([]any)) != 5 {
		t.Fatalf("partial host checks were not accounted for: %s", res.Flatten())
	}
}

func TestServerInspectionSupportsIPv6(t *testing.T) {
	fixture := strings.ReplaceAll(serverXMLFixture, `addr="192.0.2.10" addrtype="ipv4"`, `addr="2001:db8::10" addrtype="ipv6"`)
	tool, tc := serverAssessmentFixture(t, "nmap", fixture)
	res, _ := callServerAssessment(t, tool, tc, map[string]any{"mode": "services", "target": "2001:db8::10", "ports": "22"})
	argsRaw, _ := os.ReadFile(os.Getenv("ARTEX_SERVER_ARGV"))
	var args []string
	_ = json.Unmarshal(argsRaw, &args)
	if res.IsError || !strings.Contains(" "+strings.Join(args, " ")+" ", " -6 ") {
		t.Fatalf("valid IPv6 target not handed to the scanner in IPv6 mode: %v %s", args, res.Flatten())
	}
}

func TestServerInspectionBoundsOnlyTheSummary(t *testing.T) {
	line := strings.Repeat("x", 100000)
	sections := parseInspectionSections("@@ARTEX:accounts:0@@\n" + line)
	if len(sections[0]["output"].(string)) > 16000 || sections[0]["summary_truncated"] != true {
		t.Fatal("one long host output line escaped the bounded summary")
	}
}

func TestServerInspectionCancellationDoesNotLaunchAProcess(t *testing.T) {
	tool, tc := serverAssessmentFixture(t, "nmap", serverXMLFixture)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := tool.Call(ctx, json.RawMessage(`{"mode":"services","target":"192.0.2.10","ports":"22"}`), tc)
	if err != nil || !res.IsError || !strings.Contains(res.Flatten(), `"state":"canceled"`) {
		t.Fatalf("cancellation was not retained: %v %s", err, res.Flatten())
	}
	if _, err := os.Stat(os.Getenv("ARTEX_SERVER_ARGV")); !os.IsNotExist(err) {
		t.Fatal("canceled inspection started a process")
	}
}

func TestServerInspectionRequiresTaskAttributionAndApproval(t *testing.T) {
	tool, tc := serverAssessmentFixture(t, "nmap", serverXMLFixture)
	in := json.RawMessage(`{"mode":"services","target":"192.0.2.10","ports":"22"}`)
	if tool.IsReadOnly(in) || tool.IsConcurrencySafe(in) {
		t.Fatal("network inspection bypassed scheduling or operation approval flags")
	}
	for _, call := range []struct {
		ctx context.Context
		tc  *actool.ToolContext
	}{
		{context.Background(), nil},
		{WithRunInfo(context.Background(), RunInfo{TaskID: 999}), tc},
	} {
		res, err := tool.Call(call.ctx, in, call.tc)
		if err != nil || !res.IsError || !strings.Contains(res.Flatten(), "任务上下文") {
			t.Fatalf("unowned server inspection accepted: %v %s", err, res.Flatten())
		}
	}
}
