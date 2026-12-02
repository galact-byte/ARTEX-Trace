// Package assessment defines reproducible assessment plans without probing targets.
package assessment

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

type Input struct {
	Kind    string  `json:"kind"`
	Target  string  `json:"target"`
	Options Options `json:"options,omitempty"`
}

type Check struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Instruction string `json:"instruction"`
}

type Preparation struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

type Plan struct {
	Version      int                   `json:"version"`
	Kind         string                `json:"kind"`
	Label        string                `json:"label"`
	Target       string                `json:"target"`
	Description  string                `json:"description"`
	Goal         string                `json:"goal"`
	Tools        []string              `json:"tools"`
	Preparations []Preparation         `json:"preparations"`
	Checks       []Check               `json:"checks"`
	Options      Options               `json:"options"`
	Calls        map[string]Invocation `json:"calls,omitempty"`
}

// Build validates syntax only. A valid path is not proof that a file, runtime,
// device, account, or authorized target is available.
func Build(input Input) (Plan, error) {
	target := strings.TrimSpace(input.Target)
	if target == "" || len(target) > 2048 || strings.ContainsFunc(target, unicode.IsControl) {
		return Plan{}, fmt.Errorf("请填写有效的测试目标（不超过 2048 字节，不能包含控制字符）")
	}
	plan := Plan{Version: 1, Kind: input.Kind, Target: target, Tools: []string{}, Preparations: []Preparation{
		{Title: "授权与范围", Detail: "仅测试您已获授权的目标；设备、账号、真实网络与目标可达性需在执行时核实。"},
	}}
	var checks []Check
	switch input.Kind {
	case "web":
		if err := validateURL(target); err != nil {
			return Plan{}, err
		}
		plan.Label = "Web 应用"
		plan.Preparations = append(plan.Preparations, Preparation{"登录与业务路径", "公开页面可先检查；登录后业务、越权与跨角色对照需要独立测试账号和明确业务路径，缺失时必须说明未执行。"})
		checks = []Check{
			{"entry", "入口与攻击面", "确认授权 URL、重定向及实际可达入口，整理表单、接口和输入点；不要把未访问页面写成已覆盖。"},
			{"configuration", "暴露面与安全配置", "检查可观察的响应头、错误信息、敏感内容及客户端配置；保存请求、响应和判断依据。"},
			{"access", "身份与访问控制", "仅用已提供的测试身份对同一对象或操作做未登录、普通角色及其他授权角色对照；没有账号或对象时记录限制，不能凭标签判定越权。"},
			{"input", "输入与业务边界", "根据实际发现的输入点验证相关漏洞假设和业务约束；使用可复现的最小操作，不做破坏性写入；报告验证失败或未覆盖的路径。"},
		}
	case "server":
		if err := validateServer(target); err != nil {
			return Plan{}, err
		}
		plan.Label, plan.Tools = "服务器", []string{"inspect_server"}
		plan.Preparations = append(plan.Preparations, Preparation{"可达性与已有工具", "inspect_server 复用已有运行环境；检查目标和工具的实际可用性，不自动安装扫描器、不尝试未经授权的口令或配置修改。"})
		checks = []Check{
			{"entry", "主机与服务入口", "使用 inspect_server 核对指定主机、端口和协议，整理实际发现的服务；遵守授权端口范围，不自行扩大扫描。"},
			{"configuration", "服务暴露与配置", "针对已发现的服务检查版本暴露、匿名访问和可观察的安全配置；区分版本线索与已复现漏洞。"},
			{"validation", "风险验证与复现", "对已有高价值线索做非破坏性验证，保留命令参数、原始输出及目标关联；无法验证的判断标为待核实。"},
		}
	case "android":
		if !strings.EqualFold(filepath.Ext(target), ".apk") {
			return Plan{}, fmt.Errorf("Android 目标请填写 APK 文件路径")
		}
		plan.Label, plan.Tools = "Android App", []string{"inspect_android"}
		plan.Preparations = append(plan.Preparations,
			Preparation{"静态检查", "需要实际可读的 APK；元数据检查复用已安装的 aapt2，不自动安装 Android SDK。"},
			Preparation{"设备、账号与请求证据", "动态操作需要已授权且在线的 ADB 测试设备及明确 serial；请求验证需要合法取得的流量。截图、日志不能冒充抓包，不自动改变代理、证书或授权。"})
		checks = []Check{
			{"package", "安装包与配置", "使用 inspect_android 的 package 模式只读核对 APK、包名、权限和可获得的配置，列出工具缺失造成的检查空白。"},
			{"device", "设备与真实页面", "使用 inspect_android 核对已有 ADB 设备；仅在明确测试 serial 和既有授权下执行非破坏性页面流程，不覆盖安装或改变代理、证书。"},
			{"traffic", "请求与身份边界", "检查已提供的真实请求或获批测试会话中的接口证据，关联到客户端操作；做有授权身份的对照，没有真实请求或账号则明确缺口。"},
		}
	case "ios":
		if !strings.EqualFold(filepath.Ext(target), ".ipa") {
			return Plan{}, fmt.Errorf("iOS 目标请填写 IPA 文件路径")
		}
		plan.Label, plan.Tools = "iOS App", []string{"inspect_ios"}
		plan.Preparations = append(plan.Preparations,
			Preparation{"静态检查", "只读 IPA 元数据需要已安装的 Python；不在 Windows 上声称已完成真机测试。"},
			Preparation{"动态测试环境", "动态流程需要已有 Mac/Xcode、受信任测试设备和独立 Appium XCUITest 会话；核对 UDID 与 bundleId，不新建会话或修改签名、证书和授权。"})
		checks = []Check{
			{"package", "安装包与配置", "使用 inspect_ios 的 package 模式读取 IPA 与 Info.plist；仅依据实际解析到的配置给出判断，不能据此声称动态验证已通过。"},
			{"session", "测试会话与页面", "仅使用已提供的独立 Appium XCUITest 会话，核对 UDID、平台和 bundleId 后观察页面；缺少环境时停止该分支并说明限制。"},
			{"traffic", "请求与访问控制", "基于已有合法流量及真实测试身份验证接口边界；页面截图不是网络流量，身份声明不能代替账号对照。"},
		}
	case "miniapp":
		plan.Label, plan.Tools = "微信小程序", []string{"inspect_miniapp"}
		plan.Preparations = append(plan.Preparations,
			Preparation{"工程或包", "需要实际可读的微信小程序工程目录或未加密 wxapkg；不自动解密、反编译，不把其他平台当作已支持。"},
			Preparation{"开发者工具与身份", "动态流程需要已开启自动化的微信开发者工具及已有 miniprogram-automator，核对实际 appId；主动 wx.request 不等于后台被动抓包或真实身份验证。"})
		checks = []Check{
			{"source", "工程与配置", "使用 inspect_miniapp 的 source 或 package 模式只读检查现有工程或未加密包，核对 appId、页面及可见接口配置。"},
			{"workflow", "真实页面与业务路径", "仅连接已开启自动化的开发者工具，核对实际 appId 后测试指定页面路径；不 mock 请求、不关闭用户项目、不改变登录配置。"},
			{"requests", "接口与身份对照", "关联实际业务操作与原生请求或已有合法流量，对授权测试身份做接口对照；单次主动请求不能证明完整业务或鉴权安全。"},
		}
	default:
		return Plan{}, fmt.Errorf("不支持的专项类型")
	}
	plan.Description = fmt.Sprintf("%s专项测试；授权目标：%s", plan.Label, target)
	plan.Goal = "按专项执行清单逐项核查，交付可追溯的原始证据、可复现的发现及明确的未执行项目。执行结束不代表安全通过；发现使用现有可信度核验与复测流程。"
	checks = append(checks, Check{"review", "结果与证据核对", "汇总本任务已执行、受阻和未执行的项目及原因，逐条关联真实活动或产物；对疑似漏洞使用 report_finding 记录复现条件和原始证据，不把推断写成已验证结论。"})
	for i := range checks {
		checks[i].Instruction = fmt.Sprintf("授权目标：%s\n专项检查：%s\n%s\n仅在已获授权和准备条件满足时执行；不得自动安装工具、修改认证、授权、代理或证书。保存真实证据；前置条件不足时明确记录未执行的内容及原因，不得虚构通过或扩大范围。", target, checks[i].Title, checks[i].Instruction)
	}
	plan.Checks = checks
	return connectPlan(input, plan)
}

func validateURL(target string) error {
	u, err := url.Parse(target)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("请填写不含账号密码的 http:// 或 https:// 地址")
	}
	if port := u.Port(); port != "" && !validPort(port) {
		return fmt.Errorf("目标端口须在 1 到 65535 之间")
	}
	return nil
}

func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n <= 65535
}

func validateServer(target string) error {
	if strings.Contains(target, "://") {
		return validateURL(target)
	}
	if net.ParseIP(target) != nil {
		return nil
	}
	host := target
	if strings.Contains(target, ":") {
		var port string
		var err error
		host, port, err = net.SplitHostPort(target)
		if err != nil || !validPort(port) {
			return fmt.Errorf("服务器目标请填写主机、IP 或有效的主机:端口")
		}
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	if host == "" || strings.ContainsAny(host, "/\\") || strings.HasPrefix(host, "-") || strings.ContainsFunc(host, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '-'
	}) {
		return fmt.Errorf("服务器目标请填写主机或 IP，不能包含路径、空格或命令")
	}
	return nil
}

type Status struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// ExecutionStatus describes queue/activity metadata, never a security verdict.
func ExecutionStatus(state string, toolResults int) Status {
	switch state {
	case "open":
		return Status{"waiting", "待执行"}
	case "running":
		return Status{"running", "执行中"}
	case "paused":
		return Status{"paused", "已暂停"}
	case "blocked":
		return Status{"blocked", "执行受阻"}
	case "done":
		if toolResults > 0 {
			return Status{"recorded", "已结束，有工具记录"}
		}
		return Status{"unrecorded", "已结束，无工具记录"}
	case "deleted":
		return Status{"skipped", "已移除，未计入覆盖"}
	default:
		return Status{"unknown", "状态未知"}
	}
}
