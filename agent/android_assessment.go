package agent

import (
	"archive/zip"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/internal/androidruntime"
	actool "github.com/Autumn-27/norma/tool"
)

type androidAssessmentInput struct {
	Mode                string        `json:"mode"`
	PackageFile         string        `json:"package_file"`
	PackageID           string        `json:"package_id"`
	Serial              string        `json:"serial"`
	Identity            string        `json:"identity"`
	TimeoutSeconds      int           `json:"timeout_seconds"`
	Steps               []androidStep `json:"steps"`
	ProxyAddress        string        `json:"proxy_address"`
	ProxyChangeApproved bool          `json:"proxy_change_approved"`
	requireTargetPage   bool
}
type androidStep struct {
	Action      string `json:"action"`
	URL         string `json:"url"`
	Activity    string `json:"activity"`
	PackageFile string `json:"package_file"`
	Text        string `json:"text"`
	X           int    `json:"x"`
	Y           int    `json:"y"`
	X2          int    `json:"x2"`
	Y2          int    `json:"y2"`
	Keycode     int    `json:"keycode"`
}

var androidPackageID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
var androidSerial = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:\[\]-]{0,199}$`)
var androidActivity = regexp.MustCompile(`^\.?[A-Za-z][A-Za-z0-9_.$]*$`)
var androidBadgingPackage = regexp.MustCompile(`(?m)^package: name='([^']+)'`)

func (t *ToolSet) androidInspection() actool.CoreTool {
	return actool.Build(actool.Spec{Name: "inspect_android", Description: "Android 客户端检查：app 从 APK 识别包名和启动页，绑定唯一在线或指定的测试设备，只新装或复用完全相同 APK，再启动并读取页面及截图；不覆盖已有不同版本。package 只读 APK 与 aapt2 元数据，不需设备；devices 读取已有 ADB 设备（未授权/离线单列）；workflow 在明确 serial 的测试设备执行固定步骤并保留 SHA-256 原始证据。复用 PATH 中已有 adb/aapt2，不安装 SDK、不配对设备、不更改证书或设备授权；仅在操作者已明确批准时传入 proxy_change_approved=true 与 proxy_address，临时配置代理并在结束/失败/取消后核对恢复。此布尔值只是调用方声明，不代替用户批准。回环代理使用同端口 ADB reverse，不覆盖已有映射；已有 PAC 拒绝覆盖。安装拒绝覆盖已有应用。identity 仅操作者提供的标签，不证明实际登录账号。日志/截图不是网络请求采集，不代表完整客户端安全测试已通过。", Schema: map[string]any{"type": "object", "required": []string{"mode"}, "properties": map[string]any{
		"mode": map[string]any{"type": "string", "enum": []string{"package", "devices", "workflow", "app"}}, "package_file": map[string]any{"type": "string"}, "package_id": map[string]any{"type": "string"}, "serial": map[string]any{"type": "string"}, "identity": map[string]any{"type": "string"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 600},
		"proxy_address":         map[string]any{"type": "string", "description": "可选的临时代理 IPv4/主机名:端口；需操作者明确批准。回环地址自动用同端口 ADB reverse。"},
		"proxy_change_approved": map[string]any{"type": "boolean", "description": "仅在操作者已明确批准改变指定测试设备的代理时设为 true；不能由模型自行推定授权。"},
		"steps": map[string]any{"type": "array", "maxItems": 30, "items": map[string]any{"type": "object", "required": []string{"action"}, "properties": map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"install", "launch", "open_url", "tap", "swipe", "text", "keyevent", "screenshot", "source", "logcat"}}, "url": map[string]any{"type": "string"}, "activity": map[string]any{"type": "string"}, "package_file": map[string]any{"type": "string"}, "text": map[string]any{"type": "string"}, "x": map[string]any{"type": "integer"}, "y": map[string]any{"type": "integer"}, "x2": map[string]any{"type": "integer"}, "y2": map[string]any{"type": "integer"}, "keycode": map[string]any{"type": "integer"},
		}}},
	}}, Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
		var input androidAssessmentInput
		if err := json.Unmarshal(raw, &input); err != nil {
			return actool.Errorf("参数无效: " + err.Error()), nil
		}
		if err := input.validate(); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		e, err := newClientEvidence(ctx, tc, t.taskID, "android")
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		e.report["mode"] = input.Mode
		e.report["serial"] = input.Serial
		e.report["identity"] = input.Identity
		e.report["identity_verified"] = false
		e.report["package_id"] = input.PackageID
		runCtx, cancel := context.WithTimeout(ctx, time.Duration(input.TimeoutSeconds)*time.Second)
		defer cancel()
		if err := input.execute(runCtx, e); err != nil {
			e.fail(runCtx, err)
		}
		return e.finish()
	}})
}

func (r *androidAssessmentInput) validate() error {
	if r.TimeoutSeconds == 0 {
		r.TimeoutSeconds = 120
	}
	if r.TimeoutSeconds < 1 || r.TimeoutSeconds > 600 {
		return errors.New("timeout_seconds 必须为 1–600")
	}
	if r.ProxyAddress != "" {
		if r.Mode != "workflow" || !r.ProxyChangeApproved {
			return errors.New("临时代理仅允许在操作者明确批准的 workflow 中配置")
		}
		if err := validateAndroidProxy(r.ProxyAddress); err != nil {
			return err
		}
	}
	switch r.Mode {
	case "devices":
		if len(r.Steps) > 0 {
			return errors.New("devices 不接受操作步骤")
		}
	case "app":
		if r.Serial != "" && !androidSerial.MatchString(r.Serial) {
			return errors.New("serial 格式无效")
		}
		if r.PackageID != "" || len(r.Steps) != 0 {
			return errors.New("app 模式从 APK 读取包名和启动步骤，不接受手工覆盖")
		}
		if err := checkAndroidAPK(r.PackageFile); err != nil {
			return err
		}
	case "package":
		if err := checkAndroidAPK(r.PackageFile); err != nil {
			return err
		}
	case "workflow":
		if !androidSerial.MatchString(r.Serial) || !androidPackageID.MatchString(r.PackageID) || strings.TrimSpace(r.Identity) == "" || len(r.Identity) > 100 || len(r.Steps) == 0 || len(r.Steps) > 30 {
			return errors.New("workflow 需要明确的 serial、package_id、identity 和 1–30 个步骤")
		}
		for _, s := range r.Steps {
			switch s.Action {
			case "install":
				if err := checkAndroidAPK(s.PackageFile); err != nil {
					return err
				}
			case "launch":
				if !androidActivity.MatchString(s.Activity) {
					return errors.New("activity 格式无效")
				}
			case "open_url":
				u, err := url.Parse(s.URL)
				if err != nil || len(s.URL) > 8192 || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.IndexFunc(s.URL, func(c rune) bool { return c < 32 || c == 127 }) >= 0 {
					return errors.New("open_url 仅接受不含凭据、控制字符的 HTTP/HTTPS URL（最多 8192 字节）")
				}
			case "tap", "swipe":
				if s.X < 0 || s.Y < 0 || s.X2 < 0 || s.Y2 < 0 || s.X > 20000 || s.Y > 20000 || s.X2 > 20000 || s.Y2 > 20000 {
					return errors.New("操作坐标必须为 0–20000")
				}
			case "keyevent":
				if s.Keycode < 0 || s.Keycode > 999 {
					return errors.New("keycode 必须为 0–999")
				}
			case "text":
				if len(s.Text) == 0 || len(s.Text) > 1024 {
					return errors.New("text 长度必须为 1–1024")
				}
				for _, c := range s.Text {
					if c < 32 || c > 126 {
						return errors.New("ADB input text 仅接受可打印 ASCII；中文输入需单独输入法适配，不冒充已支持")
					}
				}
			case "screenshot", "source", "logcat":
			default:
				return fmt.Errorf("不支持的 Android 步骤: %s", s.Action)
			}
		}
	default:
		return errors.New("mode 必须为 package、devices、workflow 或 app")
	}
	return nil
}

func checkAndroidAPK(path string) error {
	if strings.ToLower(filepath.Ext(path)) != ".apk" {
		return errors.New("需要 APK 普通文件；AAB/IPA 不在 Android APK 模式中处理")
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("APK 必须为普通文件")
	}
	return nil
}

func (r androidAssessmentInput) execute(ctx context.Context, e *clientEvidence) (resultErr error) {
	if r.Mode == "app" {
		return r.prepareApp(ctx, e)
	}
	executable := "adb"
	if r.Mode == "package" {
		executable = "aapt2"
	}
	path, err := androidruntime.LookPath(executable)
	if err != nil {
		e.report["state"] = "unavailable"
		e.report["requires"] = []string{"已有 " + executable + " 并可从 PATH 或程序同目录 tools/android 找到；不自动安装"}
		return nil
	}
	if r.Mode == "package" {
		return r.inspectPackage(ctx, e, path)
	}
	if r.Mode == "devices" {
		raw, err := e.command(ctx, path, "devices", "devices", "-l")
		if err != nil {
			return err
		}
		devices := []map[string]any{}
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[0] == "List" || strings.HasPrefix(fields[0], "*") {
				continue
			}
			devices = append(devices, map[string]any{"serial": fields[0], "state": fields[1], "description": strings.Join(fields[2:], " ")})
		}
		e.report["devices"] = devices
		return nil
	}
	raw, err := e.command(ctx, path, "device-state", "-s", r.Serial, "get-state")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(raw)) != "device" {
		return errors.New("指定设备未处于 device 状态，不能执行工作流")
	}
	if r.ProxyAddress != "" {
		cleanup, proxyErr := prepareAndroidProxy(ctx, e, path, r.Serial, r.ProxyAddress)
		if cleanup != nil {
			defer func() { resultErr = errors.Join(resultErr, cleanup()) }()
		}
		if proxyErr != nil {
			return proxyErr
		}
	}
	steps := []map[string]any{}
	e.report["steps"] = steps
	for i, s := range r.Steps {
		stem := fmt.Sprintf("step-%02d", i+1)
		step := map[string]any{"index": i + 1, "action": s.Action, "state": "observed"}
		steps = append(steps, step)
		e.report["steps"] = steps
		args := []string{"-s", r.Serial}
		switch s.Action {
		case "install":
			// No reinstall, downgrade, permission grant, data clear or uninstall flags.
			existing, probeErr := e.command(ctx, path, stem+"-existing", "-s", r.Serial, "shell", "pm", "list", "packages", r.PackageID)
			if probeErr != nil {
				step["state"] = "refused"
				return fmt.Errorf("无法确认设备的已有应用，拒绝安装: %w", probeErr)
			}
			for _, line := range strings.Split(string(existing), "\n") {
				line = strings.TrimSpace(line)
				if line == "package:"+r.PackageID || (line != "" && !strings.HasPrefix(line, "package:")) {
					step["state"] = "refused"
					return errors.New("应用已存在或设备返回无法识别的清单，拒绝覆盖安装")
				}
			}
			// The APK identity must match the requested app before touching the device.
			aapt, lookErr := androidruntime.LookPath("aapt2")
			if lookErr != nil {
				return errors.New("安装前需已有 aapt2 校验 APK 包名")
			}
			badging, badgingErr := e.command(ctx, aapt, stem+"-package", "dump", "badging", s.PackageFile)
			if badgingErr != nil {
				return badgingErr
			}
			match := androidBadgingPackage.FindSubmatch(badging)
			if len(match) != 2 || string(match[1]) != r.PackageID {
				return errors.New("待安装 APK 包名与 package_id 不一致")
			}
			// Some emulators reject incremental installs before ADB retries successfully;
			// avoid that ambiguous partial failure and never request replacement.
			args = append(args, "install", "--no-incremental", s.PackageFile)
		case "launch":
			args = append(args, "shell", "am", "start", "-W", "-n", r.PackageID+"/"+s.Activity)
		case "open_url":
			args = append(args, "shell", "am", "start", "-W", "-a", "android.intent.action.VIEW", "-d", androidShellQuote(s.URL), "-p", r.PackageID)
		case "tap":
			args = append(args, "shell", "input", "tap", strconv.Itoa(s.X), strconv.Itoa(s.Y))
		case "swipe":
			args = append(args, "shell", "input", "swipe", strconv.Itoa(s.X), strconv.Itoa(s.Y), strconv.Itoa(s.X2), strconv.Itoa(s.Y2), "300")
		case "text":
			text := strings.ReplaceAll(s.Text, " ", "%s")
			args = append(args, "shell", "input", "text", "'"+strings.ReplaceAll(text, "'", "'\"'\"'")+"'")
		case "keyevent":
			args = append(args, "shell", "input", "keyevent", strconv.Itoa(s.Keycode))
		case "screenshot":
			args = append(args, "exec-out", "screencap", "-p")
		case "source":
			// /dev/tty may receive the XML without forwarding it to ADB stdout.
			// Stream to the process stdout directly; no device-side file is left behind.
			args = append(args, "exec-out", "uiautomator", "dump", "/proc/self/fd/1")
		case "logcat":
			args = append(args, "logcat", "-d", "-t", "500")
		}
		output, err := e.command(ctx, path, stem, args...)
		if err != nil {
			step["state"] = "failed"
			return err
		}
		// Android may briefly have no accessibility root while an Activity opens.
		// Retry only that transient response; preserve every attempt independently.
		for attempt := 1; s.Action == "source" && strings.TrimSpace(string(output)) == "ERROR: null root node returned by UiTestAutomationBridge." && attempt <= 2; attempt++ {
			select {
			case <-ctx.Done():
				step["state"] = "failed"
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			output, err = e.command(ctx, path, fmt.Sprintf("%s-retry-%d", stem, attempt), args...)
			if err != nil {
				step["state"] = "failed"
				return err
			}
		}
		text := string(output)
		if (s.Action == "launch" || s.Action == "open_url") && (strings.Contains(text, "Error:") || strings.Contains(text, "Exception")) {
			step["state"] = "failed"
			return errors.New("Activity 启动输出包含失败，未按退出码假报成功")
		}
		if s.Action == "install" {
			lines := strings.Split(strings.TrimSpace(text), "\n")
			if len(lines) == 2 {
				switch strings.TrimSpace(lines[0]) {
				case "Performing Streamed Install", "Performing Push Install", "Performing Incremental Install":
					lines = lines[1:]
				}
			}
			if len(lines) != 1 || strings.TrimSpace(lines[0]) != "Success" {
				step["state"] = "failed"
				return errors.New("安装未返回 Success")
			}
		}
		if s.Action == "source" {
			start, end := strings.Index(text, "<hierarchy"), strings.Index(text, "</hierarchy>")
			var page struct {
				XMLName xml.Name `xml:"hierarchy"`
			}
			if start < 0 || end < start || xml.Unmarshal(output[start:end+len("</hierarchy>")], &page) != nil {
				step["state"] = "failed"
				return errors.New("页面读取未返回完整有效的 hierarchy XML；导出提示不代表已取得页面证据")
			}
			if r.requireTargetPage && !androidPageContainsPackage(output[start:end+len("</hierarchy>")], r.PackageID) {
				step["state"] = "failed"
				return errors.New("页面不含所选应用，可能仍在系统提示、登录或其他窗口；不能记作目标页面覆盖")
			}
			if err := e.save(stem+".xml", output[start:end+len("</hierarchy>")]); err != nil {
				return err
			}
		}
		if s.Action == "screenshot" {
			if !strings.HasPrefix(text, "\x89PNG\r\n\x1a\n") {
				step["state"] = "failed"
				return errors.New("截图不是 PNG")
			}
			if err := e.save(stem+".png", output); err != nil {
				return err
			}
		}
	}
	return nil
}

func bytesTrim(p []byte) []byte { return []byte(strings.TrimSpace(string(p))) }

func (r androidAssessmentInput) inspectPackage(ctx context.Context, e *clientEvidence, aapt string) error {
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
		return errors.New("APK 条目过多，拒绝无界读取")
	}
	manifest := false
	native := []string{}
	dex := 0
	for _, f := range z.File {
		if f.Name == "AndroidManifest.xml" {
			manifest = true
		}
		if strings.HasSuffix(f.Name, ".dex") {
			dex++
		}
		if strings.HasPrefix(f.Name, "lib/") && strings.HasSuffix(f.Name, ".so") {
			native = append(native, f.Name)
		}
	}
	if !manifest {
		return errors.New("APK 缺少 AndroidManifest.xml")
	}
	p := map[string]any{"sha256": hash, "bytes": size, "entry_count": len(z.File), "dex_count": dex, "native_libraries": native}
	e.report["package"] = p
	badging, err := e.command(ctx, aapt, "badging", "dump", "badging", r.PackageFile)
	if err != nil {
		return err
	}
	match := androidBadgingPackage.FindSubmatch(badging)
	if len(match) != 2 || !androidPackageID.Match(match[1]) {
		return errors.New("aapt2 未返回可识别的包名")
	}
	p["package_id"] = string(match[1])
	if activity := androidBadgingActivity.FindSubmatch(badging); len(activity) == 2 {
		p["launchable_activity"] = string(activity[1])
	}
	manifestRaw, err := e.command(ctx, aapt, "manifest", "dump", "xmltree", r.PackageFile, "--file", "AndroidManifest.xml")
	if err != nil {
		return err
	}
	if len(bytesTrim(manifestRaw)) == 0 {
		return errors.New("aapt2 未返回 manifest 内容")
	}
	// Alias metadata retains the independently hashable stdout without copying it again.
	e.artifacts["manifest"] = e.artifacts["manifest.stdout"]
	after, _, err := hashClientFile(r.PackageFile)
	if err != nil {
		return err
	}
	if after != hash {
		return errors.New("分析期间 APK 内容变化，不能把输出归属到原哈希")
	}
	return nil
}
