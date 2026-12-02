package assessment

import (
	"fmt"
	"regexp"
	"strings"
)

func miniappDesktop(in Input, p Plan) (Plan, error) {
	o := in.Options
	if !o.CaptureConsent {
		return Plan{}, fmt.Errorf("请明确同意本次小程序限定域名的临时采集；不会改变系统代理或证书")
	}
	if o.Endpoint != "" || o.AppID != "" || o.Identity != "" || len(o.Paths) > 0 {
		return Plan{}, fmt.Errorf("后台采集不接受开发者工程、会话或身份参数")
	}
	if o.CaptureSeconds < 5 || o.CaptureSeconds > 180 || len(o.Domains) < 1 || len(o.Domains) > 10 {
		return Plan{}, fmt.Errorf("请填写1–10个精确授权域名及5–180秒采集时间")
	}
	seen := map[string]bool{}
	host := regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
	for i, d := range o.Domains {
		d = strings.ToLower(d)
		if len(d) > 253 || !host.MatchString(d) || seen[d] {
			return Plan{}, fmt.Errorf("采集范围必须是互不重复的精确域名，不接受URL、通配符、端口或分流规则")
		}
		seen[d] = true
		o.Domains[i] = d
	}
	p.Options = o
	p.Preparations = []Preparation{
		{"已打开的电脑小程序", "无需工程。仅对WeChatAppEx.exe与所列精确域名的TCP 443临时采集；请在采集时间内操作已打开的小程序，不会自动激活窗口。"},
		{"已有本机采集环境", "复用已有Mihomo、Java与Burp以及既有受信任证书；缺失时明确停止，不自动安装、不新增证书、不更改系统代理。"},
	}
	p.Checks = []Check{
		{"requests", "后台采集与任务证据", "授权目标：" + p.Target + "\n仅采集已明确授权的精确域名。结束或取消后恢复临时分流。请求与页面、账号的关系需独立核验，不能把采集记录当成漏洞或完整覆盖。"},
		{"review", "结果与证据核对", "复核本任务原始请求响应与未执行项；没有流量时说明原因，不虚构接口或身份验证。不自行扩展采集或重放请求。"},
	}
	p.Calls = map[string]Invocation{"requests": {"inspect_miniapp", map[string]any{"mode": "desktop", "target": p.Target, "domains": o.Domains, "capture_seconds": o.CaptureSeconds, "capture_consent": true}}}
	return p, nil
}
