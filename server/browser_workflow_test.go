package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

func browserMCPFixture(t *testing.T, run func(json.RawMessage) (string, error)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Arguments json.RawMessage `json:"arguments"`
			} `json:"params"`
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "local-browser-fixture", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "browser_run_code_unsafe", "description": "local browser executor", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"code": map[string]any{"type": "string"}}}}}}
		case "tools/call":
			text, err := run(req.Params.Arguments)
			if err != nil {
				result = map[string]any{"isError": true, "content": []any{map[string]any{"type": "text", "text": err.Error()}}}
			} else {
				result = map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
			}
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The local MCP boundary runs the generated production code in a real installed
// browser; it does not simulate cookies, DOM actions or request attribution.
func runBrowserWorkflowCode(t *testing.T, args json.RawMessage) (string, error) {
	t.Helper()
	module := os.Getenv("ARTEX_TEST_PLAYWRIGHT_MODULE")
	if module == "" {
		t.Skip("ARTEX_TEST_PLAYWRIGHT_MODULE not set; real-browser integration unavailable")
	}
	script := `const fs = require('node:fs');
const {chromium} = require(process.env.ARTEX_TEST_PLAYWRIGHT_MODULE);
(async () => {
 const browser = await chromium.launch({channel:'msedge',headless:true});
 try {
  const context = await browser.newContext();
  const page = await context.newPage();
  const args = JSON.parse(fs.readFileSync(0,'utf8'));
  const result = await (eval('(' + args.code + ')'))(page);
  console.log(JSON.stringify(result));
  console.error('remaining-contexts=' + browser.contexts().length);
 } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode=1; });`
	cmd := exec.Command("node", "--eval", script)
	cmd.Stdin = strings.NewReader(string(args))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("browser fixture: %w: %s", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "remaining-contexts=1") {
		return "", fmt.Errorf("workflow leaked contexts: %s; report: %s", stderr.String(), out)
	}
	return string(out), nil
}

func TestBrowserWorkflowIsDiscoveredAndAssembledWithItsServer(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		t.Fatal(err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pg.Close() })
	mcp := browserMCPFixture(t, func(json.RawMessage) (string, error) { return "unused", nil })
	m := &db.MCPServer{Name: "workflow-fixture", Transport: "http", URL: mcp.URL, Enabled: true}
	m.ID, err = pg.SaveMCP(m)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteMCP(m.ID) })
	const helper = "mcp__workflow-fixture__inspect_web_flow"
	t.Run("discovery", func(t *testing.T) {
		s := &Server{m: &Manager{pg: pg}}
		if err := s.discoverAndCacheMCP(context.Background(), m); err != nil {
			t.Fatal(err)
		}
		cached, err := pg.MCPToolNames(m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !contains(cached, helper) {
			t.Fatalf("browser MCP discovered but identity workflow is absent: %v", cached)
		}
	})
	a, err := pg.GetAgentByKey("planner")
	if err != nil || a == nil {
		t.Fatalf("planner: %v", err)
	}
	orig, err := pg.AgentVisible(a.ID, "mcp")
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.SetAgentVisibilityKind(a.ID, "mcp", []int64{m.ID}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.SetAgentVisibilityKind(a.ID, "mcp", orig) })
	skillDir := t.TempDir()
	wireAgentAugment(pg, skillDir, nil)
	t.Cleanup(func() { agent.ToolAugment = nil })
	t.Run("runtime", func(t *testing.T) {
		tools, _, close := agent.ToolAugment(context.Background(), "planner")
		if close != nil {
			defer close()
		}
		if names(tools)[helper] == nil {
			t.Fatalf("visible browser MCP has no identity workflow: %v", names(tools))
		}
	})
	t.Run("hidden", func(t *testing.T) {
		if err := pg.SetAgentVisibilityKind(a.ID, "mcp", nil); err != nil {
			t.Fatal(err)
		}
		tools, _, close := agent.ToolAugment(context.Background(), "planner")
		if close != nil {
			defer close()
		}
		if names(tools)[helper] != nil {
			t.Fatal("hidden MCP exposed its workflow")
		}
	})
	t.Run("skill gate", func(t *testing.T) {
		const skillName = "web-flow-fixture"
		if err := os.MkdirAll(filepath.Join(skillDir, skillName), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(skillDir, skillName, "SKILL.md"), []byte("---\nname: web-flow-fixture\ndescription: local fixture\nmcps: [workflow-fixture]\n---\nLocal fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := pg.ToggleSkillVisibility(a.ID, skillName, true); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pg.ToggleSkillVisibility(a.ID, skillName, false) })
		tools, info, close := agent.ToolAugment(context.Background(), "planner")
		if close != nil {
			defer close()
		}
		if names(tools)[helper] == nil || info.Unlock == nil || info.Unlock.Has(helper) || contains(info.GlobalNames, helper) {
			t.Fatal("skill-only workflow not locked")
		}
		info.UnlockSkill(skillName)
		if !info.Unlock.Has(helper) {
			t.Fatal("loading skill did not unlock its workflow")
		}
	})
}

func browserWorkflowUnderTest(t *testing.T) actool.CoreTool {
	t.Helper()
	if os.Getenv("ARTEX_TEST_PLAYWRIGHT_MODULE") == "" {
		t.Skip("real browser module not configured")
	}
	mcp := browserMCPFixture(t, func(args json.RawMessage) (string, error) { return runBrowserWorkflowCode(t, args) })
	cl, err := connectMCP(context.Background(), &db.MCPServer{Name: "real-fixture", Transport: "http", URL: mcp.URL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	tools, err := cl.Tools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tool := names(withBrowserWorkflows(tools))["mcp__real-fixture__inspect_web_flow"]
	if tool == nil {
		t.Fatal("browser workflow absent")
	}
	return tool
}

func TestBrowserWorkflowIsolatesIdentitiesAndRetainsRequests(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		who := "anonymous"
		if c, err := r.Cookie("who"); err == nil {
			who = c.Value
		}
		switch r.URL.Path {
		case "/login":
			if r.Method == "POST" {
				_ = r.ParseForm()
				http.SetCookie(w, &http.Cookie{Name: "who", Value: r.FormValue("name"), Path: "/", HttpOnly: true})
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			fmt.Fprint(w, `<form method="post"><input name="name"/><button>Login</button></form>`)
		case "/api/private":
			if who == "anonymous" {
				w.WriteHeader(403)
			}
			fmt.Fprintf(w, "identity=%s", who)
		default:
			fmt.Fprintf(w, `<p id="who">%s</p>`, who)
		}
	}))
	defer site.Close()
	tool := browserWorkflowUnderTest(t)
	input := fmt.Sprintf(`{"base_url":%q,"identities":[{"name":"alice","steps":[{"action":"goto","url":"/login"},{"action":"fill","selector":"input[name=name]","value":"alice"},{"action":"click","selector":"button"},{"action":"expect_text","selector":"#who","text":"alice"},{"action":"request","url":"/api/private","expect_status":200}]},{"name":"anonymous","steps":[{"action":"goto","url":"/"},{"action":"expect_text","selector":"#who","text":"anonymous"},{"action":"request","url":"/api/private","expect_status":403}]}]}`, site.URL)
	dir := t.TempDir()
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 704, ExplorationID: 705, IntentID: 706})
	res, err := tool.Call(ctx, json.RawMessage(input), &actool.ToolContext{WorkingDir: dir, ToolUseID: "flow-707"})
	if err != nil || res.IsError {
		t.Fatalf("workflow: %v %s", err, res.Flatten())
	}
	files, err := filepath.Glob(filepath.Join(dir, "web-flow-*", "result.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("raw evidence: %v %v", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var saved actool.Result
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Status     string `json:"status"`
		Identities []struct {
			Name     string `json:"name"`
			Status   string `json:"status"`
			Requests []struct {
				URL            string            `json:"url"`
				Status         int               `json:"status"`
				RequestHeaders map[string]string `json:"request_headers"`
				Body           string            `json:"body"`
			} `json:"requests"`
		} `json:"identities"`
	}
	if err := json.Unmarshal([]byte(saved.Flatten()), &report); err != nil {
		t.Fatalf("report: %v %s", err, saved.Flatten())
	}
	if report.Status != "completed" || len(report.Identities) != 2 {
		t.Fatalf("unexpected report: %s", saved.Flatten())
	}
	for i, who := range []string{"alice", "anonymous"} {
		identity := report.Identities[i]
		if identity.Name != who || identity.Status != "completed" {
			t.Fatalf("identity failed: %+v", identity)
		}
		found := false
		for _, request := range identity.Requests {
			if !strings.HasSuffix(request.URL, "/api/private") {
				continue
			}
			found = true
			wantStatus := 200
			if who == "anonymous" {
				wantStatus = 403
			}
			if request.Status != wantStatus || request.Body != "identity="+who {
				t.Fatalf("cross-identity request: %+v", request)
			}
			if who == "anonymous" && strings.Contains(request.RequestHeaders["cookie"], "alice") {
				t.Fatal("anonymous inherited Alice cookie")
			}
		}
		if !found {
			t.Fatalf("raw request absent for %s", who)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(filepath.Dir(files[0]), "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var evidence struct {
		TaskID    int64  `json:"task_id"`
		IntentID  int64  `json:"intent_id"`
		ToolUseID string `json:"tool_use_id"`
		SHA256    string `json:"sha256"`
	}
	if err := json.Unmarshal(manifest, &evidence); err != nil {
		t.Fatal(err)
	}
	if evidence.TaskID != 704 || evidence.IntentID != 706 || evidence.ToolUseID != "flow-707" || evidence.SHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		t.Fatalf("evidence ownership/hash: %s", manifest)
	}
}

func TestBrowserWorkflowReportsPartialFailureWithoutLeakingContexts(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `<p id="ready">ready</p>`) }))
	defer site.Close()
	tool := browserWorkflowUnderTest(t)
	input := fmt.Sprintf(`{"base_url":%q,"timeout_ms":1000,"identities":[{"name":"fails","steps":[{"action":"goto","url":"/"},{"action":"click","selector":"#missing"}]},{"name":"works","steps":[{"action":"goto","url":"/"},{"action":"expect_text","selector":"#ready","text":"ready"}]}]}`, site.URL)
	res, err := tool.Call(context.Background(), json.RawMessage(input), &actool.ToolContext{WorkingDir: t.TempDir()})
	if err != nil || res.IsError {
		t.Fatalf("workflow transport failed: %v %s", err, res.Flatten())
	}
	if !strings.Contains(res.Flatten(), `"status":"partial"`) || !strings.Contains(res.Flatten(), `"status":"failed"`) || !strings.Contains(res.Flatten(), `"name":"works","status":"completed"`) {
		t.Fatalf("partial results not explicit: %s", res.Flatten())
	}
}

func TestBrowserWorkflowRejectsInvalidInputBeforeExecutor(t *testing.T) {
	valid := `{"base_url":"https://example.test","identities":[{"name":"one","steps":[{"action":"goto","url":"/"}]}]}`
	calls := 0
	executor := actool.Build(actool.Spec{Name: "mcp__browser__browser_run_code", Run: func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
		calls++
		return actool.Text("unexpected"), nil
	}})
	tool := names(withBrowserWorkflows([]actool.CoreTool{executor}))["mcp__browser__inspect_web_flow"]
	for name, input := range map[string]string{
		"multiple JSON values": valid + ` {}`,
		"out of scope":         strings.Replace(valid, `"url":"/"`, `"url":"https://other.test/"`, 1),
		"unknown field":        strings.Replace(valid, `"base_url"`, `"extra":true,"base_url"`, 1),
		"empty identities":     `{"base_url":"https://example.test","identities":[]}`,
		"file URL":             strings.Replace(valid, "https://example.test", "file:///etc/passwd", 1),
	} {
		t.Run(name, func(t *testing.T) {
			calls = 0
			dir := t.TempDir()
			res, err := tool.Call(context.Background(), json.RawMessage(input), &actool.ToolContext{WorkingDir: dir})
			if err != nil || !res.IsError || calls != 0 {
				t.Fatalf("invalid input executed: calls=%d error=%v result=%s", calls, err, res.Flatten())
			}
			files, _ := os.ReadDir(dir)
			if len(files) != 0 {
				t.Fatal("invalid input created artifacts")
			}
		})
	}
}

func TestBrowserWorkflowPreservesExecutorPermissionAndTransportFailure(t *testing.T) {
	valid := json.RawMessage(`{"base_url":"https://example.test","identities":[{"name":"one","steps":[{"action":"goto","url":"/"}]}]}`)
	executor := actool.Build(actool.Spec{Name: "mcp__browser__browser_run_code", Permissions: func(_ context.Context, input json.RawMessage, _ permission.Context) permission.Decision {
		var code struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(input, &code) != nil || code.Code == "" {
			t.Fatal("permission check did not receive executable payload")
		}
		return permission.Denied("executor policy")
	}, Run: func(ctx context.Context, _ json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
		return actool.Errorf("transport lost"), context.Canceled
	}})
	tool := names(withBrowserWorkflows([]actool.CoreTool{executor}))["mcp__browser__inspect_web_flow"]
	if decision := tool.CheckPermissions(context.Background(), valid, permission.Context{}); decision.Behavior != permission.Deny || decision.Message != "executor policy" {
		t.Fatalf("permission changed: %+v", decision)
	}
	if tool.IsReadOnly(valid) || tool.IsConcurrencySafe(valid) {
		t.Fatal("workflow incorrectly advertised read-only or concurrent")
	}
	dir := t.TempDir()
	res, err := tool.Call(context.Background(), valid, &actool.ToolContext{WorkingDir: dir})
	if err != context.Canceled || !res.IsError {
		t.Fatalf("cancellation swallowed: %v %+v", err, res)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "web-flow-*", "manifest.json"))
	if len(files) != 1 {
		t.Fatal("transport failure evidence not retained")
	}
	data, _ := os.ReadFile(files[0])
	if !strings.Contains(string(data), "context canceled") {
		t.Fatalf("missing transport failure: %s", data)
	}
}
