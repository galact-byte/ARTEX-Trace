package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	actool "github.com/Autumn-27/norma/tool"
)

type iosAssessmentInput struct {
	Mode           string    `json:"mode"`
	PackageFile    string    `json:"package_file"`
	Endpoint       string    `json:"endpoint"`
	SessionID      string    `json:"session_id"`
	DeviceID       string    `json:"device_id"`
	BundleID       string    `json:"bundle_id"`
	Identity       string    `json:"identity"`
	TimeoutSeconds int       `json:"timeout_seconds"`
	Steps          []iosStep `json:"steps"`
}
type iosStep struct {
	Action   string `json:"action"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Selector string `json:"selector"`
	Text     string `json:"text"`
}

var clientSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)

func (t *ToolSet) iosInspection() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "inspect_ios", Description: "iOS 客户端检查：package 只读 IPA，通过已有 Python 标准库解析 XML/二进制 Info.plist，不需设备；session/workflow 连接独立测试环境已创建的 Appium XCUITest 会话，先核对设备 UDID、平台和 bundleId。需要目标环境已有 Mac/Xcode/受信任设备与正确签名；不安装驱动、不新建/删除会话、不改授权/证书、不清空应用数据。截图和 UI 源码不是网络抓包，identity 只是声明标签，真实设备支持须另验。", Schema: obj(map[string]any{
			"mode": map[string]any{"type": "string", "enum": []string{"package", "session", "workflow"}}, "package_file": str("本机 IPA 文件，只读"), "endpoint": str("已有 Appium HTTP(S) 地址，可含 /wd/hub；不接受 URL 用户名密码、查询参数或片段"), "session_id": str("已有测试会话 ID，不自动创建"), "device_id": str("必须与会话 appium:udid 一致"), "bundle_id": str("待测 iOS bundle ID"), "identity": str("操作者声明的账号/角色标签，不等于已验证身份"), "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 600},
			"steps": map[string]any{"type": "array", "maxItems": 30, "items": obj(map[string]any{"action": map[string]any{"type": "string", "enum": []string{"launch", "tap", "text", "screenshot", "source"}}, "x": map[string]any{"type": "integer", "minimum": 0}, "y": map[string]any{"type": "integer", "minimum": 0}, "selector": str("text 步骤的 accessibility id"), "text": str("text 步骤输入内容")}, "action")},
		}, "mode"), Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			var r iosAssessmentInput
			if err := json.Unmarshal(raw, &r); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if err := r.validate(); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			e, err := newClientEvidence(ctx, tc, t.taskID, "ios")
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			e.report["mode"] = r.Mode
			e.report["device_id"] = r.DeviceID
			e.report["bundle_id"] = r.BundleID
			e.report["identity"] = r.Identity
			e.report["identity_verified"] = false
			e.report["session_id"] = r.SessionID
			runCtx, cancel := context.WithTimeout(ctx, time.Duration(r.TimeoutSeconds)*time.Second)
			defer cancel()
			if err := r.execute(runCtx, e); err != nil {
				e.fail(runCtx, err)
			}
			return e.finish()
		}})
}

func (r *iosAssessmentInput) validate() error {
	if r.TimeoutSeconds == 0 {
		r.TimeoutSeconds = 120
	}
	if r.TimeoutSeconds < 1 || r.TimeoutSeconds > 600 {
		return errors.New("timeout_seconds 必须为 1–600")
	}
	if r.Mode == "package" {
		if strings.ToLower(filepath.Ext(r.PackageFile)) != ".ipa" {
			return errors.New("package 需要本机 IPA 文件")
		}
		return nil
	}
	if r.Mode != "session" && r.Mode != "workflow" {
		return errors.New("mode 必须为 package、session 或 workflow")
	}
	if r.Endpoint != "" {
		if _, err := clientEndpoint(r.Endpoint); err != nil {
			return err
		}
		if !clientSessionID.MatchString(r.SessionID) || r.DeviceID == "" || len(r.DeviceID) > 200 || !androidPackageID.MatchString(r.BundleID) {
			return errors.New("需要已有 session_id、device_id 和 bundle_id")
		}
	}
	if r.Mode == "workflow" {
		if r.Endpoint == "" || strings.TrimSpace(r.Identity) == "" || len(r.Identity) > 100 || len(r.Steps) == 0 || len(r.Steps) > 30 {
			return errors.New("workflow 需要独立环境 endpoint、身份标签和 1–30 个步骤")
		}
		for _, s := range r.Steps {
			switch s.Action {
			case "launch", "source", "screenshot":
			case "tap":
				if s.X < 0 || s.Y < 0 || s.X > 20000 || s.Y > 20000 {
					return errors.New("tap 坐标必须为 0–20000")
				}
			case "text":
				if s.Selector == "" || len(s.Selector) > 1000 || s.Text == "" || len(s.Text) > 4096 {
					return errors.New("text 需要 accessibility selector 和受限长度内容")
				}
			default:
				return fmt.Errorf("不支持的 iOS 步骤: %s", s.Action)
			}
		}
	} else if len(r.Steps) > 0 {
		return errors.New("session 不接受操作步骤")
	}
	return nil
}

func clientEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("endpoint 不是有效 URL")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || strings.Contains(u.Path, "..") {
		return nil, errors.New("endpoint 必须为无凭证/查询/片段的 HTTP(S) 服务地址")
	}
	return u, nil
}

type iosSessionClient struct {
	base string
	http *http.Client
	e    *clientEvidence
}

func (c iosSessionClient) request(ctx context.Context, stem, method, suffix string, body any) (any, error) {
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+suffix, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	limit := min(8*1024*1024, c.e.remaining)
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > limit {
		raw = raw[:limit]
		if err := c.e.save(stem+".response-prefix", raw); err != nil {
			return nil, err
		}
		c.e.report["output_truncated"] = true
		return nil, errors.New("远端响应超过证据上限，未视为完整")
	}
	if err := c.e.save(stem+".json", raw); err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Appium 返回 HTTP %d；不跟随重定向", resp.StatusCode)
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("Appium 响应不是 JSON: %w", err)
	}
	value, ok := envelope["value"]
	if !ok {
		return nil, errors.New("Appium 响应缺少 value")
	}
	var errorValue struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(value, &errorValue)
	if errorValue.Error != "" {
		return nil, fmt.Errorf("Appium %s: %s", errorValue.Error, errorValue.Message)
	}
	var result any
	err = json.Unmarshal(value, &result)
	return result, err
}

func (r iosAssessmentInput) execute(ctx context.Context, e *clientEvidence) error {
	if r.Mode == "package" {
		return r.inspectPackage(ctx, e)
	}
	if r.Endpoint == "" {
		e.report["state"] = "unavailable"
		e.report["requires"] = []string{"独立的 Mac/Xcode/XCUITest 测试环境和已授权设备", "已创建的 Appium 会话 endpoint、session_id、device_id 与 bundle_id；本工具不创建会话"}
		return nil
	}
	u, _ := clientEndpoint(r.Endpoint)
	u.Path = strings.TrimRight(u.Path, "/") + "/session/" + r.SessionID
	client := iosSessionClient{base: u.String(), http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, e: e}
	defer client.http.CloseIdleConnections()
	value, err := client.request(ctx, "capabilities", http.MethodGet, "/appium/capabilities", nil)
	if err != nil {
		return err
	}
	response, ok := value.(map[string]any)
	if !ok {
		return errors.New("Appium capabilities 格式无效")
	}
	caps, ok := response["capabilities"].(map[string]any)
	if !ok {
		return errors.New("Appium 未返回会话 capabilities")
	}
	if !strings.EqualFold(fmt.Sprint(caps["platformName"]), "iOS") || caps["appium:udid"] != r.DeviceID || caps["appium:bundleId"] != r.BundleID || !strings.EqualFold(fmt.Sprint(caps["appium:automationName"]), "XCUITest") {
		return errors.New("Appium 会话平台、驱动、设备或应用与声明不符，拒绝操作")
	}
	e.report["device_verified"] = true
	if r.Mode == "session" {
		return nil
	}
	steps := []map[string]any{}
	for i, s := range r.Steps {
		stem := fmt.Sprintf("step-%02d", i+1)
		step := map[string]any{"index": i + 1, "action": s.Action, "state": "observed"}
		steps = append(steps, step)
		e.report["steps"] = steps
		suffix, method := "", http.MethodGet
		var payload any
		switch s.Action {
		case "launch":
			suffix = "/execute/sync"
			method = http.MethodPost
			payload = map[string]any{"script": "mobile: launchApp", "args": []any{map[string]any{"bundleId": r.BundleID}}}
		case "screenshot":
			suffix = "/screenshot"
		case "source":
			suffix = "/source"
		case "tap":
			suffix = "/actions"
			method = http.MethodPost
			payload = map[string]any{"actions": []any{map[string]any{"type": "pointer", "id": "finger", "parameters": map[string]any{"pointerType": "touch"}, "actions": []any{map[string]any{"type": "pointerMove", "duration": 0, "x": s.X, "y": s.Y}, map[string]any{"type": "pointerDown", "button": 0}, map[string]any{"type": "pause", "duration": 50}, map[string]any{"type": "pointerUp", "button": 0}}}}}
		case "text":
			found, err := client.request(ctx, stem+"-find", http.MethodPost, "/element", map[string]any{"using": "accessibility id", "value": s.Selector})
			if err != nil {
				step["state"] = "failed"
				return err
			}
			element, ok := found.(map[string]any)
			if !ok {
				return errors.New("Appium 未返回元素")
			}
			id, ok := element["element-6066-11e4-a52e-4f735466cecf"].(string)
			if !ok || !clientSessionID.MatchString(id) {
				return errors.New("Appium 元素 ID 无效")
			}
			suffix = "/element/" + id + "/value"
			method = http.MethodPost
			payload = map[string]any{"text": s.Text}
		}
		value, err := client.request(ctx, stem, method, suffix, payload)
		if err != nil {
			step["state"] = "failed"
			return err
		}
		if s.Action == "screenshot" {
			text, ok := value.(string)
			if !ok {
				return errors.New("截图响应不是 base64 字符串")
			}
			png, err := base64.StdEncoding.DecodeString(text)
			if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
				return errors.New("截图不是有效 PNG 编码")
			}
			if err := e.save(stem+".png", png); err != nil {
				return err
			}
		}
		if s.Action == "source" {
			text, ok := value.(string)
			if !ok || text == "" {
				return errors.New("页面源码为空或类型不正确")
			}
			if err := e.save(stem+".xml", []byte(text)); err != nil {
				return err
			}
		}
	}
	return nil
}

const clientPlistPython = `import json,plistlib,sys
with open(sys.argv[1], 'rb') as f:
    value=plistlib.load(f)
if not isinstance(value,dict):
    raise ValueError('Info.plist root must be a dictionary')
json.dump(value,sys.stdout,ensure_ascii=True,default=str)
`

func (r iosAssessmentInput) inspectPackage(ctx context.Context, e *clientEvidence) error {
	hash, size, err := hashClientFile(r.PackageFile)
	if err != nil {
		return err
	}
	z, err := zip.OpenReader(r.PackageFile)
	if err != nil {
		return err
	}
	defer z.Close()
	if len(z.File) > 100000 {
		return errors.New("IPA 条目超过上限")
	}
	var plist *zip.File
	for _, f := range z.File {
		parts := strings.Split(f.Name, "/")
		if len(parts) == 3 && parts[0] == "Payload" && strings.HasSuffix(parts[1], ".app") && parts[2] == "Info.plist" {
			if plist != nil {
				return errors.New("IPA 含多个主应用 Info.plist，拒绝猜测目标")
			}
			plist = f
		}
	}
	if plist == nil {
		return errors.New("IPA 缺少 Payload/*.app/Info.plist")
	}
	reader, err := plist.Open()
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(reader, 2*1024*1024+1))
	reader.Close()
	if err != nil {
		return err
	}
	if len(raw) > 2*1024*1024 {
		return errors.New("Info.plist 超过 2 MiB 上限")
	}
	if err := e.save("Info.plist", raw); err != nil {
		return err
	}
	python, err := exec.LookPath("python")
	if err != nil {
		python, err = exec.LookPath("python3")
	}
	if err != nil {
		e.report["state"] = "unavailable"
		e.report["requires"] = []string{"已有 Python 3（仅使用标准库 plistlib，不安装依赖）；原始 Info.plist 已留证"}
		return nil
	}
	parsed, err := e.command(ctx, python, "plist", "-c", clientPlistPython, filepath.Join(e.dir, "Info.plist"))
	if err != nil {
		return err
	}
	var info map[string]any
	if err := json.Unmarshal(parsed, &info); err != nil {
		return err
	}
	id, ok := info["CFBundleIdentifier"].(string)
	if !ok || !androidPackageID.MatchString(id) {
		return errors.New("Info.plist 未提供有效的 CFBundleIdentifier")
	}
	e.report["package"] = map[string]any{"sha256": hash, "bytes": size, "entry_count": len(z.File), "bundle_id": id, "info_plist": info}
	after, _, err := hashClientFile(r.PackageFile)
	if err != nil {
		return err
	}
	if after != hash {
		return errors.New("分析期间 IPA 内容变化，证据不能归属到原哈希")
	}
	return nil
}
