package assessment

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Options holds declared connection inputs, never passwords or authorization grants.
type Options struct {
	Mode           string   `json:"mode,omitempty"`
	Ports          []int    `json:"ports,omitempty"`
	Paths          []string `json:"paths,omitempty"`
	Serial         string   `json:"serial,omitempty"`
	PackageID      string   `json:"package_id,omitempty"`
	Identity       string   `json:"identity,omitempty"`
	Endpoint       string   `json:"endpoint,omitempty"`
	SessionID      string   `json:"session_id,omitempty"`
	DeviceID       string   `json:"device_id,omitempty"`
	AppID          string   `json:"app_id,omitempty"`
	StorageState   string   `json:"storage_state,omitempty"`
	Domains        []string `json:"domains,omitempty"`
	CaptureSeconds int      `json:"capture_seconds,omitempty"`
	CaptureConsent bool     `json:"capture_consent,omitempty"`
}

type Invocation struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

func connectPlan(in Input, p Plan) (Plan, error) {
	o := in.Options
	if o.Mode == "" {
		o.Mode = "static"
	}
	if o.Mode != "static" && o.Mode != "workflow" && !(in.Kind == "android" && o.Mode == "emulator") && !(in.Kind == "miniapp" && o.Mode == "desktop") {
		return Plan{}, fmt.Errorf("接入方式无效；Android 支持模拟器自动模式，其余请选择 static 或 workflow")
	}
	if o.Mode == "emulator" && (o.PackageID != "" || o.Identity != "" || (o.Serial != "" && !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:\[\]-]{0,199}$`).MatchString(o.Serial))) {
		return Plan{}, fmt.Errorf("模拟器模式从 APK 读取应用信息，只接受可选的有效设备编号")
	}
	raw, _ := json.Marshal(o)
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	allowed := map[string]string{
		"web":     "mode paths identity storage_state",
		"server":  "mode ports",
		"android": "mode serial package_id identity",
		"ios":     "mode endpoint session_id device_id package_id identity",
		"miniapp": "mode endpoint app_id identity paths domains capture_seconds capture_consent",
	}[in.Kind]
	for k, v := range fields {
		if !strings.Contains(" "+allowed+" ", " "+k+" ") {
			return Plan{}, fmt.Errorf("%s 不接受 %s，请重新选择对应测试对象的接入信息", p.Label, k)
		}
		if s, ok := v.(string); ok && (len(s) > 2048 || strings.ContainsFunc(s, unicode.IsControl)) {
			return Plan{}, fmt.Errorf("接入字段 %s 含无效字符或过长", k)
		}
	}
	if o.Mode == "desktop" {
		return miniappDesktop(in, p)
	}
	if len(o.Domains) > 0 || o.CaptureSeconds != 0 || o.CaptureConsent {
		return Plan{}, fmt.Errorf("临时采集参数仅适用于小程序后台采集模式")
	}
	if o.Mode == "static" && (o.Serial != "" || o.PackageID != "" || o.Identity != "" || o.Endpoint != "" || o.SessionID != "" || o.DeviceID != "" || o.AppID != "" || o.StorageState != "") {
		return Plan{}, fmt.Errorf("静态模式不能携带设备或登录会话；请明确选择已有会话模式")
	}
	p.Calls = map[string]Invocation{}
	bind := func(id, tool string, args map[string]any) { p.Calls[id] = Invocation{tool, args} }
	switch in.Kind {
	case "server":
		if o.Mode != "static" {
			return Plan{}, fmt.Errorf("当前服务器入口只接入明确端口的服务检查；SSH 主机审计暂未接入此表单")
		}
		host, port := serverAddress(p.Target)
		if len(o.Ports) == 0 {
			if port > 0 {
				o.Ports = []int{port}
			} else {
				o.Ports = []int{80, 443}
			}
		}
		if len(o.Ports) > 64 {
			return Plan{}, fmt.Errorf("最多选择 64 个明确端口")
		}
		seen := map[int]bool{}
		var ports []string
		for _, n := range o.Ports {
			if n < 1 || n > 65535 || seen[n] {
				return Plan{}, fmt.Errorf("端口必须为 1–65535，不能重复")
			}
			if port > 0 && n != port {
				return Plan{}, fmt.Errorf("显式目标端口与所选端口不一致，请使用不含端口的主机名指定多个端口")
			}
			seen[n] = true
			ports = append(ports, strconv.Itoa(n))
		}
		bind("entry", "inspect_server", map[string]any{"mode": "services", "target": host, "ports": strings.Join(ports, ",")})
	case "web":
		base, _ := url.Parse(p.Target)
		if len(o.Paths) == 0 {
			o.Paths = []string{base.RequestURI()}
		}
		if len(o.Paths) > 20 {
			return Plan{}, fmt.Errorf("最多指定 20 条业务路径")
		}
		steps := make([]map[string]string, 0, len(o.Paths))
		for _, path := range o.Paths {
			u, err := url.Parse(path)
			if err != nil || len(path) > 2048 || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || u.IsAbs() || u.Host != "" || u.User != nil || strings.ContainsFunc(path, unicode.IsControl) {
				return Plan{}, fmt.Errorf("业务路径必须为目标站点内以 / 开头的相对路径")
			}
			resolved := base.ResolveReference(u)
			if resolved.Host != base.Host || resolved.Scheme != base.Scheme {
				return Plan{}, fmt.Errorf("业务路径超出目标同源范围")
			}
			steps = append(steps, map[string]string{"action": "goto", "url": resolved.String()})
		}
		if o.Mode == "workflow" {
			if err := identityLabel(o.Identity); err != nil {
				return Plan{}, err
			}
			if o.StorageState != "" && !filepath.IsAbs(o.StorageState) {
				return Plan{}, fmt.Errorf("登录状态须为浏览器服务器上的绝对文件路径")
			}
			identity := map[string]any{"name": o.Identity, "steps": steps}
			if o.StorageState != "" {
				identity["storage_state"] = o.StorageState
			}
			bind("entry", "inspect_web_flow", map[string]any{"base_url": p.Target, "identities": []any{identity}})
		}
	case "android", "ios", "miniapp":
		tool := "inspect_" + in.Kind
		static := map[string]any{"mode": "package", "package_file": p.Target}
		id := "package"
		if in.Kind == "miniapp" {
			id = "source"
			if !strings.EqualFold(filepath.Ext(p.Target), ".wxapkg") {
				static = map[string]any{"mode": "source", "project_dir": p.Target}
			}
		}
		bind(id, tool, static)
		if o.Mode == "emulator" {
			args := map[string]any{"mode": "app", "package_file": p.Target}
			if o.Serial != "" {
				args["serial"] = o.Serial
			}
			bind("device", tool, args)
		}
		if o.Mode == "workflow" {
			if err := identityLabel(o.Identity); err != nil {
				return Plan{}, err
			}
			args := map[string]any{"mode": "workflow", "identity": o.Identity}
			switch in.Kind {
			case "android":
				if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:\[\]-]{0,199}$`).MatchString(o.Serial) || !validPackage(o.PackageID) {
					return Plan{}, fmt.Errorf("Android 观察需要明确的 ADB serial、包名和测试身份标签")
				}
				args["serial"], args["package_id"] = o.Serial, o.PackageID
				args["steps"] = []any{map[string]string{"action": "source"}, map[string]string{"action": "screenshot"}}
				id = "device"
			case "ios":
				if err := connectionEndpoint(o.Endpoint, "http", "https"); err != nil {
					return Plan{}, err
				}
				if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`).MatchString(o.SessionID) || o.DeviceID == "" || len(o.DeviceID) > 200 || !validPackage(o.PackageID) {
					return Plan{}, fmt.Errorf("iOS 观察需要已有 Appium 会话 ID、设备 UDID 和 bundle ID")
				}
				args["endpoint"], args["session_id"], args["device_id"], args["bundle_id"] = o.Endpoint, o.SessionID, o.DeviceID, o.PackageID
				args["steps"] = []any{map[string]string{"action": "source"}, map[string]string{"action": "screenshot"}}
				id = "session"
			case "miniapp":
				if err := connectionEndpoint(o.Endpoint, "ws", "wss"); err != nil {
					return Plan{}, err
				}
				if !regexp.MustCompile(`^wx[0-9a-fA-F]{16}$`).MatchString(o.AppID) {
					return Plan{}, fmt.Errorf("请填写开发者工具中实际的 wx 开头 appId")
				}
				if len(o.Paths) < 1 || len(o.Paths) > 10 {
					return Plan{}, fmt.Errorf("请选择 1–10 个已有小程序页面")
				}
				var steps []any
				for _, path := range o.Paths {
					if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.Contains(path, "..") || strings.ContainsAny(path, "\\\r\n") || len(path) > 2048 {
						return Plan{}, fmt.Errorf("小程序页面须为以 / 开头的内部路径")
					}
					steps = append(steps, map[string]string{"action": "navigate", "path": path}, map[string]string{"action": "screenshot"})
				}
				args["ws_endpoint"], args["app_id"], args["steps"] = o.Endpoint, o.AppID, steps
				id = "workflow"
			}
			bind(id, tool, args)
		}
	}
	filtered := p.Checks[:0]
	for _, c := range p.Checks {
		dynamic := c.ID == "device" || c.ID == "session" || c.ID == "workflow"
		if dynamic && o.Mode != "workflow" && o.Mode != "emulator" {
			continue
		}
		if call, ok := p.Calls[c.ID]; ok {
			raw, _ := json.Marshal(call.Arguments)
			c.Instruction += "\n本检查绑定的原生调用：" + call.Tool + "\n参数：" + string(raw) + "\n保持以上目标、设备、端口和模式；前置条件不足时记录受阻，不能自行换设备或扩大范围。"
		}
		if in.Kind == "web" {
			raw, _ := json.Marshal(o.Paths)
			c.Instruction += "\n限定业务路径：" + string(raw)
		}
		filtered = append(filtered, c)
	}
	p.Options = o
	p.Checks = filtered
	return p, nil
}

func identityLabel(s string) error {
	if strings.TrimSpace(s) == "" || len(s) > 100 {
		return fmt.Errorf("请填写不超过 100 字节的测试身份标签；标签不代表登录已验证")
	}
	return nil
}
func validPackage(s string) bool {
	return regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`).MatchString(s)
}
func connectionEndpoint(raw string, schemes ...string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("连接地址无效")
	}
	valid := false
	for _, s := range schemes {
		valid = valid || u.Scheme == s
	}
	if !valid || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || strings.Contains(u.Path, "..") {
		return fmt.Errorf("请填写不含凭据、查询参数或片段的 %s 连接地址", strings.Join(schemes, "/"))
	}
	if p := u.Port(); p != "" && !validPort(p) {
		return fmt.Errorf("连接地址端口无效")
	}
	return nil
}
func serverAddress(raw string) (string, int) {
	if strings.Contains(raw, "://") {
		u, _ := url.Parse(raw)
		n, _ := strconv.Atoi(u.Port())
		if n == 0 {
			if u.Scheme == "https" {
				n = 443
			} else {
				n = 80
			}
		}
		return u.Hostname(), n
	}
	if host, p, err := net.SplitHostPort(raw); err == nil {
		n, _ := strconv.Atoi(p)
		return host, n
	}
	return raw, 0
}
