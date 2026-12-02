package assessment

import (
	"encoding/json"
	"strings"
	"testing"
)

func desktopInput(t *testing.T, options string) Input {
	t.Helper()
	var in Input
	if err := json.Unmarshal([]byte(`{"kind":"miniapp","target":"快递100","options":`+options+`}`), &in); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestMiniappDesktopNeedsConsentAndExactScope(t *testing.T) {
	valid := `{"mode":"desktop","domains":["p.kuaidi100.com","cdn.kuaidi100.com"],"capture_seconds":30,"capture_consent":true}`
	p, err := Build(desktopInput(t, valid))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Calls) != 1 || p.Calls["requests"].Tool != "inspect_miniapp" || p.Calls["requests"].Arguments["mode"] != "desktop" {
		t.Fatalf("missing persisted native capture: %+v", p.Calls)
	}
	for _, c := range p.Checks {
		if c.ID == "source" || c.ID == "workflow" {
			t.Fatalf("desktop must not require project or developer session: %+v", c)
		}
	}
	if strings.Contains(p.Description, "工程") {
		t.Fatal("desktop is not a source project")
	}
	for _, tc := range []struct{ name, old, next string }{
		{"no-consent", `"capture_consent":true`, `"capture_consent":false`},
		{"no-domain", `["p.kuaidi100.com","cdn.kuaidi100.com"]`, `[]`},
		{"wildcard", `p.kuaidi100.com`, `*.kuaidi100.com`},
		{"rule-injection", `p.kuaidi100.com`, `p.kuaidi100.com),DIRECT`},
		{"url-not-host", `p.kuaidi100.com`, `https://p.kuaidi100.com`},
		{"suffix-dot", `p.kuaidi100.com`, `p.kuaidi100.com.`},
		{"duplicate", `cdn.kuaidi100.com`, `P.KUAIDI100.COM`},
		{"unbounded", `"capture_seconds":30`, `"capture_seconds":0`},
		{"too-long", `"capture_seconds":30`, `"capture_seconds":181`},
		{"developer-session", `"mode":"desktop"`, `"mode":"desktop","endpoint":"ws://localhost:9420"`},
		{"wrong-kind", `"mode":"desktop"`, `"mode":"workflow"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Build(desktopInput(t, strings.Replace(valid, tc.old, tc.next, 1))); err == nil {
				t.Fatal("unsafe capture options accepted")
			}
		})
	}
}
