package agent

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
)

func miniappFixture(t *testing.T) (actool.CoreTool, *actool.ToolContext) {
	t.Helper()
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	for _, tool := range ts.WorkerTools() {
		if tool.Name() == "inspect_miniapp" {
			return tool, &actool.ToolContext{WorkingDir: t.TempDir()}
		}
	}
	t.Fatal("small-program package and runtime tooling missing")
	return nil, nil
}

func TestMiniappSourcePreservesProjectAndReportsClientConfiguration(t *testing.T) {
	tool, tc := miniappFixture(t)
	project := t.TempDir()
	os.Mkdir(filepath.Join(project, "src"), 0700)
	config := []byte(`{"appid":"wx0123456789abcdef","miniprogramRoot":"src/"}`)
	os.WriteFile(filepath.Join(project, "project.config.json"), config, 0600)
	os.WriteFile(filepath.Join(project, "src", "app.json"), []byte(`{"pages":["pages/index/index"],"permission":{"scope.userLocation":{"desc":"fixture"}},"networkTimeout":{"request":10000}}`), 0600)
	res, b := androidCall(t, tool, tc, map[string]any{"mode": "source", "project_dir": project})
	if res.IsError || b["app_id"] != "wx0123456789abcdef" || b["verification"] != "unverified" {
		t.Fatal(res.Flatten())
	}
	if b["artifacts"].(map[string]any)["app.json"] == nil {
		t.Fatal("client configuration not retained")
	}
	after, _ := os.ReadFile(filepath.Join(project, "project.config.json"))
	if !bytes.Equal(after, config) {
		t.Fatal("source configuration was changed")
	}
}

func miniappPackage(t *testing.T, badOffset bool) string {
	t.Helper()
	name := []byte("/app.json")
	body := []byte(`{"pages":["pages/index/index"]}`)
	var index bytes.Buffer
	for _, n := range []uint32{1, uint32(len(name))} {
		binary.Write(&index, binary.BigEndian, n)
	}
	index.Write(name)
	offset := uint32(14 + index.Len() + 8)
	if badOffset {
		offset = 1
	}
	binary.Write(&index, binary.BigEndian, offset)
	binary.Write(&index, binary.BigEndian, uint32(len(body)))
	var out bytes.Buffer
	out.WriteByte(0xbe)
	binary.Write(&out, binary.BigEndian, uint32(0))
	binary.Write(&out, binary.BigEndian, uint32(index.Len()))
	binary.Write(&out, binary.BigEndian, uint32(len(body)))
	out.WriteByte(0xed)
	out.Write(index.Bytes())
	out.Write(body)
	path := filepath.Join(t.TempDir(), "fixture.wxapkg")
	os.WriteFile(path, out.Bytes(), 0600)
	return path
}

func TestMiniappPackageReadsIndexAndRejectsMalformedRanges(t *testing.T) {
	tool, tc := miniappFixture(t)
	path := miniappPackage(t, false)
	before, _ := os.ReadFile(path)
	res, b := androidCall(t, tool, tc, map[string]any{"mode": "package", "package_file": path})
	if res.IsError || b["package"].(map[string]any)["entry_count"] != float64(1) || b["artifacts"].(map[string]any)["app.json"] == nil {
		t.Fatal(res.Flatten())
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("original wxapkg changed")
	}
	res, _ = androidCall(t, tool, tc, map[string]any{"mode": "package", "package_file": miniappPackage(t, true)})
	if !res.IsError {
		t.Fatal("wxapkg accepted offsets into header")
	}
	encrypted := filepath.Join(t.TempDir(), "encrypted.wxapkg")
	os.WriteFile(encrypted, []byte("V1MMWX fixture"), 0600)
	res, b = androidCall(t, tool, tc, map[string]any{"mode": "package", "package_file": encrypted})
	if !res.IsError || b["state"] != "unsupported" {
		t.Fatal(res.Flatten())
	}
}

const miniappSDKFixture = `const fs=require('node:fs');
const track=(m)=>fs.appendFileSync(process.env.ARTEX_MINIAPP_FIXTURE_LOG,m+'\n');
module.exports={connect:async ({wsEndpoint})=>{
track('connect:'+wsEndpoint);if(wsEndpoint.includes('hang'))return new Promise(()=>{});
const page={path:'pages/index/index',query:{},$:async(selector)=>selector==='.missing'?null:{tap:async()=>track('tap'),input:async()=>track('input'),outerWxml:async()=>'<view>Fixture</view>'}};
return {on:(event)=>{if(!['console','exception'].includes(event))throw Error('unsupported event:'+event)},
callWxMethod:async(name,params)=>{track(name);if(name==='getAccountInfoSync')return {miniProgram:{appId:process.env.ARTEX_MINIAPP_FIXTURE_APP_ID||'wx0123456789abcdef',envVersion:'develop',version:'fixture'}};if(name==='request')return {statusCode:200,header:{'Content-Type':'application/json'},data:{owner:'fixture'}};throw Error('unexpected wx method')},
systemInfo:async()=>({platform:'devtools',SDKVersion:'fixture'}),currentPage:async()=>page,navigateTo:async(url)=>{track('navigate:'+url);return page},
screenshot:async()=>Buffer.from('\x89PNG\r\n\x1a\nfixture','binary').toString('base64'),
mockWxMethod:()=>{throw Error('must not replace native wx.request')},close:()=>{track('CLOSE');throw Error('must not close user project')},disconnect:()=>track('disconnect')};}};
`

func setupMiniappSDK(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("local Node required for adapter contract validation")
	}
	dir := t.TempDir()
	sdk := filepath.Join(dir, "index.cjs")
	os.WriteFile(sdk, []byte(miniappSDKFixture), 0600)
	log := filepath.Join(dir, "calls.log")
	t.Setenv("ARTEX_MINIPROGRAM_AUTOMATOR_MODULE", sdk)
	t.Setenv("ARTEX_MINIAPP_FIXTURE_LOG", log)
	return log
}

func miniappInput() map[string]any {
	return map[string]any{"mode": "workflow", "ws_endpoint": "ws://127.0.0.1:9420", "app_id": "wx0123456789abcdef", "identity": "reader", "steps": []map[string]any{{"action": "navigate", "path": "/pages/index/index"}, {"action": "tap", "selector": ".button"}, {"action": "input", "selector": "input", "text": "fixture"}, {"action": "wxml", "selector": "view"}, {"action": "screenshot"}, {"action": "request", "url": "https://fixture.invalid/api/me", "expected_status": 200}}}
}

func TestMiniappRuntimeUsesNativeMethodsAndDisconnectsWithoutClosing(t *testing.T) {
	tool, tc := miniappFixture(t)
	log := setupMiniappSDK(t)
	res, b := androidCall(t, tool, tc, miniappInput())
	if res.IsError || b["app_id"] != "wx0123456789abcdef" || b["identity_verified"] != false || b["capture_complete"] != false || b["request_count"] != float64(1) {
		t.Fatal(res.Flatten())
	}
	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), "request\n") || !strings.Contains(string(calls), "disconnect\n") || strings.Contains(string(calls), "CLOSE") {
		t.Fatalf("SDK lifecycle incorrect: %s", calls)
	}
	if b["artifacts"].(map[string]any)["step-05.png"] == nil || b["artifacts"].(map[string]any)["step-06.json"] == nil {
		t.Fatal("runtime evidence missing")
	}
}

func TestMiniappWrongAppOrFailureRetainsEvidenceAndDisconnects(t *testing.T) {
	for _, kind := range []string{"wrong-app", "missing-element", "status"} {
		t.Run(kind, func(t *testing.T) {
			tool, tc := miniappFixture(t)
			log := setupMiniappSDK(t)
			input := miniappInput()
			switch kind {
			case "wrong-app":
				t.Setenv("ARTEX_MINIAPP_FIXTURE_APP_ID", "wxaaaaaaaaaaaaaaaa")
			case "missing-element":
				input["steps"] = []map[string]any{{"action": "tap", "selector": ".missing"}}
			case "status":
				input["steps"] = []map[string]any{{"action": "request", "url": "https://fixture.invalid/api/me", "expected_status": 403}}
			}
			res, b := androidCall(t, tool, tc, input)
			if !res.IsError || b["state"] != "partial" || b["artifacts"] == nil {
				t.Fatal(res.Flatten())
			}
			calls, _ := os.ReadFile(log)
			if !strings.Contains(string(calls), "disconnect\n") {
				t.Fatal("failed runtime left attached")
			}
			if kind == "wrong-app" && strings.Contains(string(calls), "navigate:") {
				t.Fatal("wrong project was operated")
			}
		})
	}
}

func TestMiniappTimeoutMissingSDKAndInvalidInputAreNotSuccess(t *testing.T) {
	tool, tc := miniappFixture(t)
	setupMiniappSDK(t)
	input := miniappInput()
	input["ws_endpoint"] = "ws://hang:9420"
	input["timeout_seconds"] = 1
	start := time.Now()
	res, b := androidCall(t, tool, tc, input)
	if !res.IsError || b["state"] != "timed_out" || time.Since(start) > 4*time.Second {
		t.Fatal(res.Flatten())
	}
	t.Setenv("ARTEX_MINIPROGRAM_AUTOMATOR_MODULE", filepath.Join(t.TempDir(), "missing.cjs"))
	res, b = androidCall(t, tool, tc, miniappInput())
	if !res.IsError || b["state"] != "unavailable" || b["requires"] == nil {
		t.Fatal(res.Flatten())
	}
	input = miniappInput()
	input["steps"] = []map[string]any{{"action": "evaluate", "text": "erase()"}}
	raw, _ := json.Marshal(input)
	res, err := tool.Call(WithRunInfo(context.Background(), RunInfo{TaskID: 42}), raw, tc)
	if err != nil || !res.IsError {
		t.Fatal("arbitrary JS is not an allowed workflow step")
	}
}

func TestMiniappSourceDoesNotFollowRootOutsideProject(t *testing.T) {
	tool, tc := miniappFixture(t)
	project := t.TempDir()
	raw, _ := json.Marshal(map[string]any{"appid": "wx0123456789abcdef", "miniprogramRoot": "../"})
	os.WriteFile(filepath.Join(project, "project.config.json"), raw, 0600)
	res, _ := androidCall(t, tool, tc, map[string]any{"mode": "source", "project_dir": project})
	if !res.IsError {
		t.Fatal("source root escaped project")
	}
}
