package server

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

//go:embed browser_workflow.js
var browserWorkflowScript string

type webFlowStep struct {
	Action       string `json:"action"`
	URL          string `json:"url,omitempty"`
	Selector     string `json:"selector,omitempty"`
	Value        string `json:"value,omitempty"`
	Text         string `json:"text,omitempty"`
	Method       string `json:"method,omitempty"`
	Body         string `json:"body,omitempty"`
	ContentType  string `json:"content_type,omitempty"`
	ExpectStatus int    `json:"expect_status,omitempty"`
}

type webFlowIdentity struct {
	Name         string        `json:"name"`
	StorageState string        `json:"storage_state,omitempty"`
	Steps        []webFlowStep `json:"steps"`
}

type webFlowInput struct {
	BaseURL      string            `json:"base_url"`
	Identities   []webFlowIdentity `json:"identities"`
	TimeoutMS    int               `json:"timeout_ms,omitempty"`
	RunTimeoutMS int               `json:"run_timeout_ms,omitempty"`
}

// The helper is part of the existing server's tool list, so direct visibility,
// deferred discovery and skill unlocks are applied to it by the same call gate.
func withBrowserWorkflows(tools []actool.CoreTool) []actool.CoreTool {
	out := append([]actool.CoreTool(nil), tools...)
	seen := map[string]bool{}
	for _, t := range tools {
		seen[t.Name()] = true
	}
	for _, t := range tools {
		for _, suffix := range []string{"__browser_run_code", "__browser_run_code_unsafe"} {
			if !strings.HasPrefix(t.Name(), "mcp__") || !strings.HasSuffix(t.Name(), suffix) {
				continue
			}
			name := strings.TrimSuffix(t.Name(), suffix) + "__inspect_web_flow"
			if !seen[name] {
				out = append(out, newBrowserWorkflow(name, t))
				seen[name] = true
			}
		}
	}
	return out
}

func newBrowserWorkflow(name string, executor actool.CoreTool) actool.CoreTool {
	stepSchema := map[string]any{"type": "object", "properties": map[string]any{
		"action":   map[string]any{"type": "string", "enum": []string{"goto", "fill", "click", "press", "select", "check", "expect_text", "request"}},
		"url":      map[string]any{"type": "string", "description": "仅限 base_url 同源的绝对或相对 URL"},
		"selector": map[string]any{"type": "string"}, "value": map[string]any{"type": "string"}, "text": map[string]any{"type": "string"},
		"method": map[string]any{"type": "string"}, "body": map[string]any{"type": "string"}, "content_type": map[string]any{"type": "string"}, "expect_status": map[string]any{"type": "integer"},
	}, "required": []string{"action"}, "additionalProperties": false}
	return actool.Build(actool.Spec{
		Name:        name,
		Description: "ARTEX 本地编排辅助工具，复用本 MCP 已配置的 Chromium/Edge Playwright 执行器（需要 CDP，不支持 Firefox/WebKit）；在独立浏览器上下文中串行执行多身份、多步骤页面/接口验证，不支持弹出窗口流程。每个身份自行提供登录步骤或浏览器服务器上的 storage_state 文件，不借用当前浏览器登录。保留同源请求/响应与任务归属、SHA-256；响应体单条最多 128 KiB、总计 2 MiB，截断明确标记；接口步骤的隐式请求头无法完整取得，会标记采集不完整；沿用流量证据明文策略，可能含敏感数据，勿公开原始证据。失败与截断单列；不自动判定漏洞或绕过审批。",
		Schema: map[string]any{"type": "object", "properties": map[string]any{
			"base_url": map[string]any{"type": "string"},
			"identities": map[string]any{"type": "array", "minItems": 1, "maxItems": 8, "items": map[string]any{"type": "object", "properties": map[string]any{
				"name": map[string]any{"type": "string"}, "storage_state": map[string]any{"type": "string", "description": "可选，浏览器 MCP 服务器上已有的 Playwright storageState 路径"}, "steps": map[string]any{"type": "array", "minItems": 1, "maxItems": 100, "items": stepSchema},
			}, "required": []string{"name", "steps"}, "additionalProperties": false}},
			"timeout_ms":     map[string]any{"type": "integer", "description": "单步超时，默认 5000，范围 100–30000 毫秒"},
			"run_timeout_ms": map[string]any{"type": "integer", "description": "整个流程超时，默认 60000，范围 1000–300000 毫秒"},
		}, "required": []string{"base_url", "identities"}, "additionalProperties": false},
		Permissions: func(ctx context.Context, in json.RawMessage, pc permission.Context) permission.Decision {
			payload, err := browserWorkflowPayload(in)
			if err != nil {
				return permission.AskUser(err.Error())
			}
			return executor.CheckPermissions(ctx, payload, pc)
		},
		Run: func(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			payload, err := browserWorkflowPayload(in)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if tc == nil || tc.WorkingDir == "" {
				return actool.Errorf("缺少任务工作目录，无法保留原始证据"), nil
			}
			if err := ctx.Err(); err != nil {
				return actool.Result{}, err
			}
			dir, err := os.MkdirTemp(tc.WorkingDir, "web-flow-")
			if err != nil {
				return actool.Errorf("创建证据目录失败：" + err.Error()), nil
			}
			res, callErr := executor.Call(ctx, payload, tc)
			raw, err := json.MarshalIndent(res, "", "  ")
			if err == nil {
				err = os.WriteFile(filepath.Join(dir, "result.json"), raw, 0o600)
			}
			if err != nil {
				return actool.Errorf("保存流程原始结果失败：" + err.Error()), callErr
			}
			ri := agent.RunInfoFrom(ctx)
			manifest := map[string]any{"task_id": ri.TaskID, "exploration_id": ri.ExplorationID, "intent_id": ri.IntentID, "session_id": ri.SessionID, "tool_use_id": tc.ToolUseID, "executor": executor.Name(), "file": "result.json", "sha256": fmt.Sprintf("%x", sha256.Sum256(raw)), "transport_error": nil}
			if callErr != nil {
				manifest["transport_error"] = callErr.Error()
			}
			data, err := json.MarshalIndent(manifest, "", "  ")
			if err == nil {
				err = os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o600)
			}
			if err != nil {
				return actool.Errorf("保存证据归属失败：" + err.Error()), callErr
			}
			res.Content = append(res.Content, actool.Text("\n原始流程证据与校验清单："+dir).Content...)
			return res, callErr
		},
	})
}

func browserWorkflowPayload(in json.RawMessage) (json.RawMessage, error) {
	if !json.Valid(in) {
		return nil, fmt.Errorf("流程参数必须是单个有效 JSON 对象")
	}
	var v webFlowInput
	decoder := json.NewDecoder(strings.NewReader(string(in)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&v); err != nil {
		return nil, fmt.Errorf("流程参数无效：%w", err)
	}
	base, err := url.Parse(v.BaseURL)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") || base.User != nil {
		return nil, fmt.Errorf("base_url 必须是无嵌入凭据的 HTTP(S) URL")
	}
	if len(v.Identities) < 1 || len(v.Identities) > 8 {
		return nil, fmt.Errorf("需要 1–8 个身份")
	}
	if v.TimeoutMS == 0 {
		v.TimeoutMS = 5000
	}
	if v.RunTimeoutMS == 0 {
		v.RunTimeoutMS = 60000
	}
	if v.TimeoutMS < 100 || v.TimeoutMS > 30000 || v.RunTimeoutMS < 1000 || v.RunTimeoutMS > 300000 {
		return nil, fmt.Errorf("超时超出允许范围")
	}
	seen := map[string]bool{}
	for i := range v.Identities {
		identity := &v.Identities[i]
		identity.Name = strings.TrimSpace(identity.Name)
		if identity.Name == "" || len(identity.Name) > 100 || seen[identity.Name] || len(identity.Steps) < 1 || len(identity.Steps) > 100 {
			return nil, fmt.Errorf("身份名称必须唯一非空，每个身份需要 1–100 个步骤")
		}
		seen[identity.Name] = true
		for j := range identity.Steps {
			s := &identity.Steps[j]
			switch s.Action {
			case "goto", "request":
				if s.URL == "" {
					return nil, fmt.Errorf("%s 步骤缺少 URL", s.Action)
				}
				u, err := url.Parse(s.URL)
				if err != nil {
					return nil, fmt.Errorf("步骤 URL 无效：%w", err)
				}
				u = base.ResolveReference(u)
				if !strings.EqualFold(u.Host, base.Host) || u.Scheme != base.Scheme || u.User != nil {
					return nil, fmt.Errorf("步骤 URL 超出 base_url 同源范围")
				}
				s.URL = u.String()
			case "fill", "click", "press", "select", "check", "expect_text":
				if strings.TrimSpace(s.Selector) == "" {
					return nil, fmt.Errorf("%s 步骤缺少 selector", s.Action)
				}
				if s.Action == "expect_text" && s.Text == "" {
					return nil, fmt.Errorf("expect_text 缺少非空 text")
				}
			default:
				return nil, fmt.Errorf("不支持的步骤 action：%s", s.Action)
			}
			if s.ExpectStatus != 0 && (s.ExpectStatus < 100 || s.ExpectStatus > 599) {
				return nil, fmt.Errorf("expect_status 无效")
			}
			if s.Action == "request" {
				s.Method = strings.ToUpper(s.Method)
				if s.Method == "" {
					s.Method = "GET"
				}
				switch s.Method {
				case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
				default:
					return nil, fmt.Errorf("不支持的 HTTP 方法")
				}
			}
		}
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{"code": "async page => { const input = " + string(data) + "; return await (" + browserWorkflowScript + ")(page,input); }"})
}
