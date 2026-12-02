package miniappcapture

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type memoryAPI struct {
	rules   []Rule
	mode    string
	tun     bool
	puts    int
	failPut bool
	bodies  [][]byte
}

func (a *memoryAPI) Call(ctx context.Context, method, path string, input, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if method == "GET" && path == "/proxies" {
		b := []byte(`{"proxies":{"user-group":{"type":"Selector","now":"DIRECT"}}}`)
		return json.Unmarshal(b, mustRaw(out))
	}
	if method == "PUT" && strings.HasPrefix(path, "/proxies/") {
		return nil
	}
	if method == "GET" && path == "/configs" {
		b, _ := json.Marshal(map[string]any{"mode": a.mode, "tun": map[string]bool{"enable": a.tun}})
		return json.Unmarshal(b, mustRaw(out))
	}
	if method == "GET" && path == "/rules" {
		b, _ := json.Marshal(map[string]any{"rules": a.rules})
		return json.Unmarshal(b, mustRaw(out))
	}
	if method == "PUT" && path == "/configs?force=true" {
		a.puts++
		body := input.(map[string]any)["payload"].(string)
		a.bodies = append(a.bodies, []byte(body))
		var d map[string]any
		if err := yaml.Unmarshal([]byte(body), &d); err != nil {
			return err
		}
		a.rules = nil
		for _, r := range d["rules"].([]any) {
			parts := strings.Split(r.(string), ",")
			if parts[0] == "AND" {
				a.rules = append(a.rules, Rule{Type: "And", Payload: r.(string), Proxy: parts[len(parts)-1]})
			} else if parts[0] == "MATCH" {
				a.rules = append(a.rules, Rule{Type: "Match", Proxy: parts[1]})
			} else {
				a.rules = append(a.rules, Rule{Type: parts[0], Payload: parts[1], Proxy: parts[2]})
			}
		}
		if a.failPut {
			a.failPut = false
			return errors.New("reply lost after mutation")
		}
		return nil
	}
	return errors.New("unexpected API call: " + method + " " + path)
}
func mustRaw(v any) *json.RawMessage { return v.(*json.RawMessage) }
func routeFixture(t *testing.T) (*Route, *memoryAPI) {
	t.Helper()
	source := filepath.Join(t.TempDir(), "config.yaml")
	raw := []byte("mode: rule\nfind-process-mode: strict\ntun:\n  enable: false\nproxy-groups:\n  - name: user-group\n    type: select\n    proxies: [DIRECT]\nrules:\n  - DOMAIN-SUFFIX,example.org,user-group\n  - MATCH,DIRECT\n")
	if err := os.WriteFile(source, raw, 0600); err != nil {
		t.Fatal(err)
	}
	a := &memoryAPI{mode: "rule", rules: []Rule{{Type: "DomainSuffix", Payload: "example.org", Proxy: "user-group"}, {Type: "Match", Proxy: "DIRECT"}}}
	r := &Route{API: a, Source: source, Name: "artex-miniapp-test123", Domains: []string{"p.kuaidi100.com", "cdn.kuaidi100.com"}, Port: 17889}
	return r, a
}
func TestMiniappSourceRulesMatchesMihomoGeoIPCanonicalPayload(t *testing.T) {
	rules, err := sourceRules(map[string]any{"rules": []any{"GEOIP,LAN,DIRECT,no-resolve", "GEOIP,CN,DIRECT", "MATCH,DIRECT"}})
	if err != nil {
		t.Fatal(err)
	}
	for i, payload := range []string{"lan", "cn"} {
		if rules[i].Type != "geoip" || rules[i].Payload != payload || rules[i].Proxy != "DIRECT" {
			t.Fatalf("rule %d differs from live Mihomo representation: %+v", i, rules[i])
		}
	}
}

func TestMiniappRouteScopedAndRestored(t *testing.T) {
	r, a := routeFixture(t)
	ctx := context.Background()
	original, _ := os.ReadFile(r.Source)
	if err := r.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if a.puts != 1 || len(a.rules) != 4 {
		t.Fatalf("routing not installed %+v", a)
	}
	installed := string(a.bodies[0])
	for _, host := range r.Domains {
		want := "AND,((PROCESS-NAME,WeChatAppEx.exe),(DOMAIN," + host + "),(DST-PORT,443))," + r.Name
		if !strings.Contains(installed, want) {
			t.Fatalf("missing exact process/host/443 constraint: %s", installed)
		}
	}
	if strings.Contains(installed, "DOMAIN-SUFFIX,p.kuaidi") || strings.Contains(installed, "socks5") {
		t.Fatal("broadened or SOCKS loop route")
	}
	if err := r.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if len(a.rules) != 2 || a.puts != 2 || string(a.bodies[1]) != string(original) {
		t.Fatal("original live config not restored")
	}
	after, _ := os.ReadFile(r.Source)
	if string(after) != string(original) {
		t.Fatal("source config overwritten")
	}
	if err := r.Restore(ctx); err != nil || a.puts != 2 {
		t.Fatal("restore must be idempotent")
	}
}
func TestMiniappRouteFailClosed(t *testing.T) {
	for _, variant := range []string{"global", "tun", "live-diverged", "invalid-host", "unsafe-proxy-name", "source-changed"} {
		t.Run(variant, func(t *testing.T) {
			r, a := routeFixture(t)
			switch variant {
			case "global":
				a.mode = "global"
			case "tun":
				a.tun = true
			case "live-diverged":
				a.rules[0].Proxy = "DIRECT"
			case "invalid-host":
				r.Domains = []string{"*.kuaidi100.com"}
			case "unsafe-proxy-name":
				r.Name = "bad,DIRECT"
			case "source-changed":
				_ = os.WriteFile(r.Source, []byte("rules: []\n"), 0600)
			}
			if err := r.Apply(context.Background()); err == nil || a.puts != 0 {
				t.Fatalf("unsafe config applied: %v, puts %d", err, a.puts)
			}
		})
	}
}
func TestMiniappRouteRestoresAfterPartialApply(t *testing.T) {
	r, a := routeFixture(t)
	a.failPut = true
	if err := r.Apply(context.Background()); err == nil {
		t.Fatal("lost apply acknowledgement hidden")
	}
	if err := r.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(a.rules) != 2 || a.puts != 2 {
		t.Fatal("ambiguous apply must still restore")
	}
}
func TestMiniappRouteDoesNotOverwriteConcurrentUserChanges(t *testing.T) {
	for _, file := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "file"}[file], func(t *testing.T) {
			r, a := routeFixture(t)
			if err := r.Apply(context.Background()); err != nil {
				t.Fatal(err)
			}
			if file {
				_ = os.WriteFile(r.Source, []byte("# user changed\nrules: []\n"), 0600)
			} else {
				a.rules = append(a.rules, Rule{Type: "Match", Proxy: "new-user-route"})
			}
			if err := r.Restore(context.Background()); err == nil || a.puts != 1 {
				t.Fatal("concurrent change overwritten or ignored")
			}
		})
	}
}
func TestMiniappRouteCancelledBeforeApply(t *testing.T) {
	r, a := routeFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.Apply(ctx); err == nil || a.puts > 0 {
		t.Fatal("cancelled call changed routing")
	}
}
