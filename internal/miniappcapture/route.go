package miniappcapture

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type API interface {
	Call(context.Context, string, string, any, any) error
}
type Rule struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
	Proxy   string `json:"proxy"`
}
type Route struct {
	API               API
	Source, Name      string
	Domains           []string
	Port              int
	original          []byte
	before, installed []Rule
	changed, restored bool
}

func ValidateDomains(domains []string) error {
	if len(domains) < 1 || len(domains) > 10 {
		return errors.New("需要1–10个精确域名")
	}
	host := regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
	seen := map[string]bool{}
	for _, s := range domains {
		if len(s) > 253 || !host.MatchString(s) || seen[s] {
			return errors.New("域名须为小写、精确且不重复；禁止通配符、URL和分流表达式")
		}
		seen[s] = true
	}
	return nil
}
func readAPI(ctx context.Context, api API, path string, out any) error {
	var raw json.RawMessage
	if err := api.Call(ctx, "GET", path, nil, &raw); err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
func (r *Route) rules(ctx context.Context) ([]Rule, error) {
	var v struct {
		Rules []Rule `json:"rules"`
	}
	err := readAPI(ctx, r.API, "/rules", &v)
	for i := range v.Rules {
		v.Rules[i].Type = normalizeType(v.Rules[i].Type)
	}
	return v.Rules, err
}
func (r *Route) selections(ctx context.Context) (map[string]string, error) {
	var v struct {
		Proxies map[string]struct {
			Type string `json:"type"`
			Now  string `json:"now"`
		} `json:"proxies"`
	}
	if err := readAPI(ctx, r.API, "/proxies", &v); err != nil {
		return nil, err
	}
	selections := map[string]string{}
	for name, p := range v.Proxies {
		if strings.EqualFold(p.Type, "selector") && p.Now != "" {
			selections[name] = p.Now
		}
	}
	return selections, nil
}
func (r *Route) load(ctx context.Context, data []byte, selections map[string]string) error {
	if err := r.API.Call(ctx, "PUT", "/configs?force=true", map[string]any{"payload": string(data)}, nil); err != nil {
		return err
	}
	var err error
	for group, name := range selections {
		err = errors.Join(err, r.API.Call(ctx, "PUT", "/proxies/"+url.PathEscape(group), map[string]any{"name": name}, nil))
	}
	return err
}
func (r *Route) Apply(ctx context.Context) error {
	if r.changed {
		return errors.New("本采集会话已启动，不能重复修改路由")
	}
	if err := ValidateDomains(r.Domains); err != nil {
		return err
	}
	if !regexp.MustCompile(`^artex-miniapp-[a-zA-Z0-9]{6,40}$`).MatchString(r.Name) || r.Port < 1024 || r.Port > 65535 {
		return errors.New("临时代理标识或端口无效")
	}
	data, err := os.ReadFile(r.Source)
	if err != nil {
		return err
	}
	if len(data) > 4*1024*1024 {
		return errors.New("本机代理配置超过4 MiB")
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return err
	}
	if cfg["mode"] != "rule" || cfg["find-process-mode"] != "strict" {
		return errors.New("仅支持已有rule模式与strict进程识别；不会修改用户模式")
	}
	var live struct {
		Mode string `json:"mode"`
		Tun  struct {
			Enable bool `json:"enable"`
		} `json:"tun"`
	}
	if err := readAPI(ctx, r.API, "/configs", &live); err != nil {
		return err
	}
	if live.Mode != "rule" || live.Tun.Enable {
		return errors.New("当前代理模式或TUN不满足限定采集条件，不自动切换")
	}
	expected, err := sourceRules(cfg)
	if err != nil {
		return err
	}
	actual, err := r.rules(ctx)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, actual) {
		return errors.New("运行中规则与本机源配置不一致，拒绝重载覆盖")
	}
	selections, err := r.selections(ctx)
	if err != nil {
		return err
	}
	proxies, _ := cfg["proxies"].([]any)
	for _, item := range proxies {
		if p, ok := item.(map[string]any); ok && p["name"] == r.Name {
			return errors.New("临时代理名称冲突")
		}
	}
	cfg["proxies"] = append(proxies, map[string]any{"name": r.Name, "type": "http", "server": "127.0.0.1", "port": r.Port})
	old := cfg["rules"].([]any)
	scoped := make([]any, 0, len(old)+len(r.Domains))
	for _, host := range r.Domains {
		scoped = append(scoped, "AND,((PROCESS-NAME,WeChatAppEx.exe),(DOMAIN,"+host+"),(DST-PORT,443)),"+r.Name)
	}
	cfg["rules"] = append(scoped, old...)
	payload, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	// Keep the recoverable state before the mutation: a lost PUT acknowledgement is ambiguous.
	r.original = data
	r.before = actual
	r.changed = true
	if err := r.load(ctx, payload, selections); err != nil {
		return err
	}
	installed, err := r.rules(ctx)
	if err != nil {
		return err
	}
	if len(installed) != len(actual)+len(r.Domains) || !reflect.DeepEqual(installed[len(r.Domains):], actual) {
		return errors.New("临时分流未按预期生效，必须回滚")
	}
	for _, rule := range installed[:len(r.Domains)] {
		if rule.Proxy != r.Name || normalizeType(rule.Type) != "and" {
			return errors.New("临时分流身份不匹配")
		}
	}
	r.installed = installed
	return nil
}
func (r *Route) Restore(ctx context.Context) error {
	if !r.changed || r.restored {
		return nil
	}
	source, err := os.ReadFile(r.Source)
	if err != nil {
		return err
	}
	if !bytes.Equal(source, r.original) {
		return errors.New("用户源配置已改变，未覆盖；需人工核对临时分流")
	}
	actual, err := r.rules(ctx)
	if err != nil {
		return err
	}
	if reflect.DeepEqual(actual, r.before) {
		r.restored = true
		return nil
	}
	owned := len(actual) == len(r.before)+len(r.Domains)
	if owned {
		for _, rule := range actual[:len(r.Domains)] {
			owned = owned && rule.Proxy == r.Name && normalizeType(rule.Type) == "and"
		}
		owned = owned && reflect.DeepEqual(actual[len(r.Domains):], r.before)
	}
	if !owned || (r.installed != nil && !reflect.DeepEqual(actual, r.installed)) {
		return errors.New("运行中规则被其他操作修改，未覆盖外部修改；需人工核对临时分流")
	}
	selections, err := r.selections(ctx)
	if err != nil {
		return err
	}
	if err := r.load(ctx, r.original, selections); err != nil {
		return err
	}
	actual, err = r.rules(ctx)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(actual, r.before) {
		return errors.New("恢复请求结束但规则尚未恢复，不能报告成功")
	}
	r.restored = true
	return nil
}
func normalizeType(s string) string { return strings.ToLower(strings.ReplaceAll(s, "-", "")) }
func sourceRules(cfg map[string]any) ([]Rule, error) {
	raw, ok := cfg["rules"].([]any)
	if !ok || len(raw) == 0 {
		return nil, errors.New("源配置没有可核验规则")
	}
	var result []Rule
	for _, item := range raw {
		text, ok := item.(string)
		if !ok {
			return nil, errors.New("源规则不是字符串")
		}
		parts := strings.Split(text, ",")
		if len(parts) < 2 || parts[0] == "AND" || parts[0] == "OR" || parts[0] == "NOT" {
			return nil, errors.New("当前已有复杂临时规则，不安全重载")
		}
		rule := Rule{Type: normalizeType(parts[0])}
		if rule.Type == "match" {
			rule.Proxy = parts[1]
		} else {
			if len(parts) < 3 {
				return nil, errors.New("源规则格式无效")
			}
			rule.Payload = parts[1]
			rule.Proxy = parts[2]
		}
		if rule.Type == "geoip" {
			rule.Payload = strings.ToLower(rule.Payload)
		}
		if rule.Type == "ipcidr" || rule.Type == "ipcidr6" {
			_, ipnet, err := net.ParseCIDR(rule.Payload)
			if err != nil {
				return nil, fmt.Errorf("源CIDR规则无效")
			}
			rule.Payload = ipnet.String()
			rule.Type = "ipcidr"
		}
		result = append(result, rule)
	}
	return result, nil
}
