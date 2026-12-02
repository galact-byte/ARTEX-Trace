package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

type controlledProvider struct {
	llm.Provider
	mu    sync.Mutex
	calls int
	max   int
}

func (p *controlledProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.mu.Lock()
	if p.calls >= p.max {
		p.mu.Unlock()
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("controlled comparison budget: %d/%d exhausted", p.calls, p.max)
	}
	p.calls++
	p.mu.Unlock()
	return p.Provider.Complete(ctx, req)
}

func (p *controlledProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		yield(llm.StreamEvent{}, fmt.Errorf("streaming disabled for controlled comparison"))
	}
}

type controlledHook struct {
	mu     sync.Mutex
	events []map[string]any
}

func (h *controlledHook) PreToolUse(_ context.Context, name string, input []byte) (bool, string, []byte) {
	allowed := name == "bench_request" || name == "report_finding" || name == "record_fact" || name == "insert_assets"
	h.mu.Lock()
	h.events = append(h.events, map[string]any{"phase": "pre", "name": name, "blocked": !allowed})
	h.mu.Unlock()
	return !allowed, "controlled comparison permits only bench_request, report_finding, record_fact and insert_assets", nil
}

func (h *controlledHook) PostToolUse(_ context.Context, name string, _, result []byte, isErr bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, map[string]any{"phase": "post", "name": name, "result_len": len(result), "is_error": isErr})
}

func (*controlledHook) Stop(context.Context, []llm.Message) (bool, []string, string) {
	return false, nil, ""
}

func newControlledComparisonWorker(t *testing.T, provider llm.Provider, work string, extra ...actool.CoreTool) (*Worker, *controlledProvider) {
	t.Helper()
	// Keep settlement inside the gateway's eight-call group allowance. The
	// product default is ten settlement turns; do not change that global policy.
	previous := WrapupMaxTurnsOverride
	WrapupMaxTurnsOverride = func(key string) (int, bool) {
		if key == "worker" {
			return 2, true
		}
		if previous != nil {
			return previous(key)
		}
		return 0, false
	}
	t.Cleanup(func() { WrapupMaxTurnsOverride = previous })
	bounded := &controlledProvider{Provider: provider, max: 8}
	worker := NewWorker(bounded, "deepseek-flash", work,
		transcript.NewStore(filepath.Join(work, "transcripts")), 0, 6, extra...)
	worker.SetNonStreaming(func() bool { return true })
	worker.SetMaxTokens(func() int { return 2048 })
	worker.SetRunTimeout(4 * time.Minute)
	return worker, bounded
}

func TestControlledModelComparison(t *testing.T) {
	root := os.Getenv("ARTEX_BENCH_ROOT")
	label := os.Getenv("ARTEX_BENCH_VERSION")
	gateway := os.Getenv("ARTEX_BENCH_GATEWAY")
	target := os.Getenv("ARTEX_BENCH_TARGET")
	scenario := os.Getenv("ARTEX_BENCH_SCENARIO")
	inputFile := os.Getenv("ARTEX_BENCH_INPUT")
	if root == "" || gateway == "" || scenario == "" || (label != "baseline" && label != "current") {
		t.Skip("explicitly authorized controlled comparison with scenario routing")
	}
	if !strings.HasPrefix(target, "http://127.0.0.1:") || !strings.HasPrefix(gateway, "http://127.0.0.1:") {
		t.Fatal("comparison requires loopback-only gateway and target")
	}
	instruction := ""
	if inputFile != "" {
		raw, err := os.ReadFile(inputFile)
		if err != nil {
			t.Fatal(err)
		}
		instruction = string(raw)
	}
	if instruction == "" {
		t.Fatal("ARTEX_BENCH_INPUT must point to a readable scenario instruction file")
	}

	work := filepath.Join(root, fmt.Sprintf("%s-%s-worker", label, scenario))
	if err := os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	dsn, _, err := db.DSN()
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	task, err := d.CreateTask(
		fmt.Sprintf("controlled %s comparison (%s)", scenario, label),
		instruction, nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	ts := d.Exploration(task.ExplorationID)
	iid, err := ts.AddIntent(map[string]any{
		"title":       fmt.Sprintf("受控 %s 场景测试", scenario),
		"instruction": instruction,
		"target":      target,
	}, 10, nil, "human")
	if err != nil {
		t.Fatal(err)
	}
	intent, err := ts.GetNode(iid)
	if err != nil {
		t.Fatal(err)
	}

	var requestLog struct {
		mu      sync.Mutex
		entries []map[string]any
	}
	client := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	probe := writeTool("bench_request",
		"向本机测试目标发送 HTTP 请求。method 仅允许 GET 或 POST，path 以 / 开头。"+
			"POST 时传 body（JSON 字符串），GET 不传。"+
			"可传 headers 对象设置请求头（如 Authorization）。"+
			"返回 status、headers 和 body。每次最多一个请求。",
		obj(map[string]any{
			"method":  map[string]any{"type": "string", "enum": []string{"GET", "POST"}},
			"path":    map[string]any{"type": "string"},
			"body":    map[string]any{"type": "string"},
			"headers": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
		}, "method", "path"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var args struct {
				Method  string            `json:"method"`
				Path    string            `json:"path"`
				Body    string            `json:"body"`
				Headers map[string]string `json:"headers"`
			}
			if err := json.Unmarshal(in, &args); err != nil {
				return actool.Errorf("invalid arguments"), nil
			}
			if args.Method != "GET" && args.Method != "POST" {
				return actool.Errorf("only GET and POST allowed"), nil
			}
			if !strings.HasPrefix(args.Path, "/") {
				return actool.Errorf("path must start with /"), nil
			}
			var bodyReader io.Reader
			if args.Body != "" {
				bodyReader = strings.NewReader(args.Body)
			}
			req, err := http.NewRequestWithContext(ctx, args.Method, target+args.Path, bodyReader)
			if err != nil {
				return actool.Errorf("invalid request"), nil
			}
			if args.Body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			for k, v := range args.Headers {
				req.Header.Set(k, v)
			}
			resp, err := client.Do(req)
			if err != nil {
				return actool.Errorf("request failed"), nil
			}
			data, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
			resp.Body.Close()
			if err != nil {
				return actool.Errorf("response read failed"), nil
			}
			respHeaders := make(map[string]string)
			for k := range resp.Header {
				respHeaders[k] = resp.Header.Get(k)
			}
			entry := map[string]any{
				"method": args.Method, "path": args.Path,
				"status": resp.StatusCode, "body": string(data),
			}
			requestLog.mu.Lock()
			requestLog.entries = append(requestLog.entries, entry)
			requestLog.mu.Unlock()
			result := map[string]any{
				"status":  resp.StatusCode,
				"headers": respHeaders,
				"body":    string(data),
			}
			raw, _ := json.Marshal(result)
			return actool.Text(string(raw)), nil
		})

	provider, err := llm.NewProvider(llm.Config{
		Format:               llm.FormatOpenAI,
		BaseURL:              gateway,
		APIKey:               "controlled-comparison-no-secret",
		Model:                "deepseek-flash",
		MaxRetries:           -1,
		EmptyResponseRetries: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	worker, bounded := newControlledComparisonWorker(t, provider, work, probe)
	hook := &controlledHook{}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	reason, writes, runErr := worker.Execute(ctx, "worker", task.ID, nil, ts, intent, hook, nil, nil, nil)

	findings, err := ts.ListByKind("finding", 100)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := ts.ListByKind("fact", 100)
	if err != nil {
		t.Fatal(err)
	}

	report := map[string]any{
		"version":        label,
		"scenario":       scenario,
		"model":          "deepseek-flash",
		"task_id":        task.ID,
		"intent_id":      iid,
		"reason":         reason,
		"writes":         writes,
		"findings":       findings,
		"facts":          facts,
		"tool_events":    hook.events,
		"provider_calls": bounded.calls,
		"http_requests":  requestLog.entries,
		"note":           "controlled live-model comparison with bounded budget; not a full assessment",
	}
	if runErr != nil {
		report["run_error"] = runErr.Error()
	}
	raw, _ := json.MarshalIndent(report, "", "  ")
	outPath := filepath.Join(root, fmt.Sprintf("%s-%s-result.json", label, scenario))
	if err := os.WriteFile(outPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("version=%s scenario=%s calls=%d http_requests=%d findings=%d facts=%d reason=%s run_error=%v",
		label, scenario, bounded.calls, len(requestLog.entries), len(findings), len(facts), reason, runErr)
}
