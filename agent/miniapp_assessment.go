package agent

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	actool "github.com/Autumn-27/norma/tool"
)

//go:embed miniapp_workflow.js
var miniappWorkflowScript string
var miniappID = regexp.MustCompile(`^wx[0-9a-fA-F]{16}$`)

type miniappAssessmentInput struct {
	Mode           string        `json:"mode"`
	Target         string        `json:"target"`
	Domains        []string      `json:"domains"`
	CaptureSeconds int           `json:"capture_seconds"`
	CaptureConsent bool          `json:"capture_consent"`
	ProjectDir     string        `json:"project_dir"`
	PackageFile    string        `json:"package_file"`
	WSEndpoint     string        `json:"ws_endpoint"`
	AppID          string        `json:"app_id"`
	Identity       string        `json:"identity"`
	TimeoutSeconds int           `json:"timeout_seconds"`
	Steps          []miniappStep `json:"steps"`
}
type miniappStep struct {
	Action         string            `json:"action"`
	Path           string            `json:"path"`
	Selector       string            `json:"selector"`
	Text           string            `json:"text"`
	URL            string            `json:"url"`
	Method         string            `json:"method"`
	Headers        map[string]string `json:"headers"`
	Data           json.RawMessage   `json:"data"`
	ExpectedStatus int               `json:"expected_status"`
}

func (t *ToolSet) miniappInspection() actool.CoreTool {
	return actool.Build(actool.Spec{Name: "inspect_miniapp", Description: "微信小程序专项：desktop 仅按当前任务已保存的明确授权，对WeChatAppEx.exe和精确域名TLS443做有时限的被动采集，取消或任务所属进程退出仍恢复分流；不激活窗口、不新增证书、不改系统代理。原始请求响应归入任务，不等于已验证漏洞或完整覆盖。source 只读已有工程配置；package 只读未加密 wxapkg 的索引和 app.json，不解密/反编译；workflow 通过已有 Node/miniprogram-automator 连接已开启自动化的开发者工具，核对实际 appId 后操作页面并留证。只使用原生 SDK 方法，不 mock wx.request，不更改登录/安全配置，不关闭用户项目。request 步骤记录主动发起的原生 wx.request，不是后台被动抓包，不证明账号身份/授权无漏洞。其他平台/加密包/真机能力必须单独验证。", Schema: obj(map[string]any{
		"mode": map[string]any{"type": "string", "enum": []string{"source", "package", "workflow", "desktop"}}, "project_dir": str("已有微信小程序工程目录"), "package_file": str("只读未加密 wxapkg"), "ws_endpoint": str("已开启自动化的开发者工具 WebSocket 地址"), "app_id": str("预期 wx 开头的 appId，运行前必须匹配"), "identity": str("声明的账号/角色标签；不等于真实身份已验证"), "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 600},
		"target":          str("已保存任务中的小程序名称"),
		"domains":         map[string]any{"type": "array", "items": str("任务已授权的精确域名"), "minItems": 1, "maxItems": 10},
		"capture_seconds": map[string]any{"type": "integer", "minimum": 5, "maximum": 180},
		"capture_consent": map[string]any{"type": "boolean", "description": "必须与任务创建时保存的明确授权相符；模型自行声明无效"},
		"steps":           map[string]any{"type": "array", "maxItems": 30, "items": obj(map[string]any{"action": map[string]any{"type": "string", "enum": []string{"navigate", "tap", "input", "wxml", "screenshot", "request"}}, "path": str("navigate 的内部页面路径"), "selector": str("tap/input/wxml 的 WXSS 选择器"), "text": str("input 输入内容"), "url": str("request 的授权目标 HTTP(S) URL"), "method": map[string]any{"type": "string", "enum": []string{"GET", "POST"}}, "headers": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}}, "data": map[string]any{}, "expected_status": map[string]any{"type": "integer", "minimum": 100, "maximum": 599}}, "action")},
	}, "mode"), Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
		var r miniappAssessmentInput
		if err := json.Unmarshal(raw, &r); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		if r.Mode == "desktop" {
			return t.miniappDesktopCapture(ctx, r, tc)
		}
		if err := r.validate(); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		e, err := newClientEvidence(ctx, tc, t.taskID, "wechat-miniapp")
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		e.report["mode"] = r.Mode
		e.report["identity"] = r.Identity
		e.report["identity_verified"] = false
		e.report["app_id"] = r.AppID
		e.report["request_count"] = 0
		runCtx, cancel := context.WithTimeout(ctx, time.Duration(r.TimeoutSeconds)*time.Second)
		defer cancel()
		if err := r.execute(runCtx, e); err != nil {
			e.fail(runCtx, err)
		}
		return e.finish()
	}})
}

func (r *miniappAssessmentInput) validate() error {
	if r.TimeoutSeconds == 0 {
		r.TimeoutSeconds = 120
	}
	if r.TimeoutSeconds < 1 || r.TimeoutSeconds > 600 {
		return errors.New("timeout_seconds 必须为 1–600")
	}
	switch r.Mode {
	case "source":
		if r.ProjectDir == "" {
			return errors.New("source 需要 project_dir")
		}
		return nil
	case "package":
		if strings.ToLower(filepath.Ext(r.PackageFile)) != ".wxapkg" {
			return errors.New("package 需要 wxapkg 文件")
		}
		return nil
	case "workflow":
	default:
		return errors.New("mode 必须为 source、package 或 workflow")
	}
	u, err := url.Parse(r.WSEndpoint)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("需要无内嵌凭证/查询/片段的 ws_endpoint")
	}
	if !miniappID.MatchString(r.AppID) || strings.TrimSpace(r.Identity) == "" || len(r.Identity) > 100 || len(r.Steps) < 1 || len(r.Steps) > 30 {
		return errors.New("workflow 需要 app_id、身份标签和 1–30 个步骤")
	}
	for _, s := range r.Steps {
		switch s.Action {
		case "navigate":
			if !strings.HasPrefix(s.Path, "/") || strings.HasPrefix(s.Path, "//") || strings.Contains(s.Path, "..") || len(s.Path) > 2048 {
				return errors.New("navigate 需要内部绝对页面路径")
			}
		case "tap", "input", "wxml":
			if s.Selector == "" || len(s.Selector) > 1000 || len(s.Text) > 4096 {
				return errors.New("步骤需要受限长度的 selector/text")
			}
		case "screenshot":
		case "request":
			u, err := url.Parse(s.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(s.URL) > 8192 {
				return errors.New("request 需要明确授权的 HTTP(S) 目标")
			}
			if s.Method != "" && s.Method != "GET" && s.Method != "POST" {
				return errors.New("request method 仅接受 GET/POST")
			}
			if s.ExpectedStatus != 0 && (s.ExpectedStatus < 100 || s.ExpectedStatus > 599) {
				return errors.New("expected_status 必须为 HTTP 状态码")
			}
			if len(s.Headers) > 100 || len(s.Data) > 1024*1024 {
				return errors.New("请求数据超过上限")
			}
		default:
			return fmt.Errorf("不支持的小程序步骤: %s", s.Action)
		}
	}
	return nil
}

func (r miniappAssessmentInput) execute(ctx context.Context, e *clientEvidence) error {
	switch r.Mode {
	case "source":
		return r.inspectSource(e)
	case "package":
		return r.inspectPackage(e)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		e.report["state"] = "unavailable"
		e.report["requires"] = []string{"已有 Node.js 和 miniprogram-automator；不自动安装"}
		return nil
	}
	input, _ := json.Marshal(r)
	if err := e.save("workflow-input.json", input); err != nil {
		return err
	}
	module := os.Getenv("ARTEX_MINIPROGRAM_AUTOMATOR_MODULE")
	if module == "" {
		module = "miniprogram-automator"
	}
	raw, runErr := e.command(ctx, node, "runtime", "-e", miniappWorkflowScript, module, filepath.Join(e.dir, "workflow-input.json"))
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 4096), 8*1024*1024)
	steps := []map[string]any{}
	finished := false
	for scanner.Scan() {
		var event struct {
			Kind   string          `json:"kind"`
			Value  json.RawMessage `json:"value"`
			Name   string          `json:"name"`
			Error  string          `json:"error"`
			Base64 string          `json:"base64"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return errors.Join(runErr, fmt.Errorf("SDK 返回非结构化事件: %w", err))
		}
		switch event.Kind {
		case "unavailable":
			e.report["state"] = "unavailable"
			e.report["requires"] = []string{"已有 miniprogram-automator（默认 Node 模块，或 ARTEX_MINIPROGRAM_AUTOMATOR_MODULE 指向已有安装）", "开发者工具已登录并为待测项目开启自动化；不自动修改安全设置"}
			e.report["error"] = event.Error
		case "environment":
			var value map[string]any
			if err := json.Unmarshal(event.Value, &value); err != nil {
				return err
			}
			e.report["runtime"] = value
			e.report["app_id_verified"] = true
		case "step":
			var value map[string]any
			if err := json.Unmarshal(event.Value, &value); err != nil {
				return err
			}
			steps = append(steps, value)
			e.report["steps"] = steps
			if value["action"] == "request" {
				n, _ := e.report["request_count"].(int)
				e.report["request_count"] = n + 1
			}
		case "artifact":
			if event.Name == "" || filepath.Base(event.Name) != event.Name {
				return errors.New("SDK 证据名称无效")
			}
			data, err := base64.StdEncoding.DecodeString(event.Base64)
			if err != nil {
				return err
			}
			if strings.HasSuffix(event.Name, ".png") && !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
				return errors.New("SDK 截图不是 PNG")
			}
			if err := e.save(event.Name, data); err != nil {
				return err
			}
		case "error":
			runErr = errors.Join(runErr, errors.New(event.Error))
		case "done":
			finished = true
		case "console", "exception":
		default:
			return errors.New("SDK 事件类型无效")
		}
	}
	if err := scanner.Err(); err != nil {
		return errors.Join(runErr, err)
	}
	if e.report["state"] == "unavailable" {
		return nil
	}
	if !finished && runErr == nil {
		runErr = errors.New("SDK 未正常结束，保留已有证据")
	}
	return runErr
}

func readClientJSON(file string) ([]byte, map[string]any, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, errors.New("配置不是普通文件")
	}
	data, err := io.ReadAll(io.LimitReader(f, 1024*1024+1))
	if err != nil {
		return nil, nil, err
	}
	if len(data) > 1024*1024 {
		return nil, nil, errors.New("客户端配置超过 1 MiB")
	}
	var value map[string]any
	err = json.Unmarshal(data, &value)
	if err == nil && value == nil {
		err = errors.New("客户端配置必须为 JSON 对象")
	}
	return data, value, err
}

func clientProjectFile(root, relative string) (string, error) {
	if filepath.IsAbs(relative) || strings.Contains(relative, "\\") {
		return "", errors.New("工程内路径必须为相对路径")
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	file, err := filepath.EvalSymlinks(filepath.Join(resolvedRoot, filepath.FromSlash(relative)))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(resolvedRoot, file)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("客户端配置指向工程外部")
	}
	return file, nil
}
func (r miniappAssessmentInput) inspectSource(e *clientEvidence) error {
	root, err := filepath.Abs(r.ProjectDir)
	if err != nil {
		return err
	}
	configPath, err := clientProjectFile(root, "project.config.json")
	if err != nil {
		return err
	}
	configRaw, config, err := readClientJSON(configPath)
	if err != nil {
		return err
	}
	if err := e.save("project.config.json", configRaw); err != nil {
		return err
	}
	id, ok := config["appid"].(string)
	if !ok || !miniappID.MatchString(id) {
		return errors.New("工程未提供有效微信小程序 appid；不把游客/其他平台项目当作已识别")
	}
	subroot, _ := config["miniprogramRoot"].(string)
	if filepath.IsAbs(subroot) || strings.Contains(subroot, "\\") {
		return errors.New("miniprogramRoot 不得指向工程外部")
	}
	appPath, err := clientProjectFile(root, path.Join(subroot, "app.json"))
	if err != nil {
		return err
	}
	appRaw, app, err := readClientJSON(appPath)
	if err != nil {
		return err
	}
	if err := e.save("app.json", appRaw); err != nil {
		return err
	}
	e.report["app_id"] = id
	e.report["client_config"] = app
	e.report["source_read_only"] = true
	return nil
}

func (r miniappAssessmentInput) inspectPackage(e *clientEvidence) error {
	hash, size, err := hashClientFile(r.PackageFile)
	if err != nil {
		return err
	}
	f, err := os.Open(r.PackageFile)
	if err != nil {
		return err
	}
	defer f.Close()
	header := make([]byte, 14)
	if _, err := io.ReadFull(f, header); err != nil {
		e.report["state"] = "unsupported"
		e.report["requires"] = []string{"可读取的未加密 wxapkg，或原始工程；不自动解密"}
		return nil
	}
	if header[0] != 0xbe || header[13] != 0xed {
		e.report["state"] = "unsupported"
		e.report["requires"] = []string{"未加密的 BE/ED 头 wxapkg；加密/其他版本/平台须单独分析"}
		return nil
	}
	indexSize := int64(binary.BigEndian.Uint32(header[5:9]))
	bodySize := int64(binary.BigEndian.Uint32(header[9:13]))
	if indexSize < 4 || indexSize > 8*1024*1024 || indexSize+bodySize+14 != size {
		return errors.New("wxapkg 索引/数据长度无效")
	}
	index := make([]byte, int(indexSize))
	if _, err := io.ReadFull(f, index); err != nil {
		return err
	}
	count := binary.BigEndian.Uint32(index[:4])
	if count > 100000 {
		return errors.New("wxapkg 文件数超过上限")
	}
	offset := 4
	entries := []map[string]any{}
	seen := map[string]bool{}
	var appRaw []byte
	for i := uint32(0); i < count; i++ {
		if offset+4 > len(index) {
			return errors.New("wxapkg 索引不完整")
		}
		nameLen := int(binary.BigEndian.Uint32(index[offset : offset+4]))
		offset += 4
		if nameLen < 1 || nameLen > 4096 || offset+nameLen+8 > len(index) {
			return errors.New("wxapkg 文件名长度无效")
		}
		name := string(index[offset : offset+nameLen])
		offset += nameLen
		start := int64(binary.BigEndian.Uint32(index[offset : offset+4]))
		length := int64(binary.BigEndian.Uint32(index[offset+4 : offset+8]))
		offset += 8
		if !utf8.ValidString(name) || strings.ContainsRune(name, 0) || strings.Contains(name, "\\") || path.Clean(name) != name || strings.Contains(name, "..") || seen[name] {
			return errors.New("wxapkg 文件名无效或重复")
		}
		seen[name] = true
		if start < 14+indexSize || start+length > size {
			return errors.New("wxapkg 文件范围越界")
		}
		entries = append(entries, map[string]any{"name": name, "offset": start, "bytes": length})
		if name == "app.json" || name == "/app.json" {
			if appRaw != nil || length > 1024*1024 {
				return errors.New("wxapkg app.json 重复或超过上限")
			}
			appRaw = make([]byte, int(length))
			if _, err := f.ReadAt(appRaw, start); err != nil {
				return err
			}
		}
	}
	if offset != len(index) {
		return errors.New("wxapkg 索引存在未解释尾部数据")
	}
	indexRaw, _ := json.MarshalIndent(entries, "", "  ")
	if err := e.save("package-index.json", indexRaw); err != nil {
		return err
	}
	if appRaw != nil {
		var app map[string]any
		if err := json.Unmarshal(appRaw, &app); err != nil || app == nil {
			return errors.New("wxapkg app.json 不是有效配置对象")
		}
		if err := e.save("app.json", appRaw); err != nil {
			return err
		}
		e.report["client_config"] = app
	}
	e.report["package"] = map[string]any{"sha256": hash, "bytes": size, "entry_count": count, "format": "plaintext-wxapkg-be-ed-index", "app_id_verified": false}
	after, _, err := hashClientFile(r.PackageFile)
	if err != nil {
		return err
	}
	if hash != after {
		return errors.New("wxapkg 分析期间内容变化")
	}
	return nil
}
