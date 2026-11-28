package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
)

// Capture is limited by interface, loopback address, fixture port, size and time.
// It neither changes a device security control nor captures unrelated programs.
func TestAndroidAuthorizedAndroGoatDirectTraffic(t *testing.T) {
	serial, base := os.Getenv("ARTEX_TEST_ANDROID_SERIAL"), os.Getenv("ARTEX_TEST_ANDROID_EVIDENCE_DIR")
	dumpcap, tshark := os.Getenv("ARTEX_TEST_DUMPCAP"), os.Getenv("ARTEX_TEST_TSHARK")
	captureInterface := os.Getenv("ARTEX_TEST_CAPTURE_INTERFACE")
	if serial == "" || os.Getenv("ARTEX_TEST_ANDROID_APP_APPROVED") != "1" || os.Getenv("ARTEX_TEST_ANDROID_PROXY_APPROVED") != "1" || dumpcap == "" || tshark == "" || captureInterface != `\Device\NPF_Loopback` {
		t.Skip("requires an authorized original App, own ADB mapping, and installed loopback-only packet capture")
	}
	if !filepath.IsAbs(base) || !filepath.IsAbs(dumpcap) || !filepath.IsAbs(tshark) {
		t.Fatal("independent evidence directory and explicit installed capture executables required")
	}
	work, err := os.MkdirTemp(base, "direct-run-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("device=%s evidence=%s", serial, work)
	ctx, cancel := context.WithTimeout(WithRunInfo(context.Background(), RunInfo{TaskID: 42, IntentID: 7}), 150*time.Second)
	defer cancel()
	tc := &actool.ToolContext{WorkingDir: work}
	e, err := newClientEvidence(ctx, tc, 42, "android-direct-local")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if t.Failed() {
			e.report["state"] = "partial"
		}
		if _, err := e.finish(); err != nil {
			t.Error(err)
		}
	}()
	adb := func(stem string, args ...string) []byte {
		t.Helper()
		out, err := e.command(ctx, "adb", stem, append([]string{"-s", serial}, args...)...)
		if err != nil {
			t.Fatalf("%s: %v: %s", stem, err, out)
		}
		return out
	}
	for _, key := range []string{"http_proxy", "global_http_proxy_host", "global_http_proxy_port", "global_proxy_pac_url"} {
		value := strings.TrimSpace(string(adb("before-"+key, "shell", "settings", "get", "global", key)))
		if value != "null" && value != "" && !(key == "http_proxy" && value == ":0") {
			t.Fatal("direct control requires an already unproxied device; it will not overwrite user settings")
		}
	}
	installed := strings.TrimSpace(string(adb("installed-path", "shell", "pm", "path", "owasp.sat.agoat")))
	if !strings.HasPrefix(installed, "package:/data/app/") || strings.Contains(installed, "\n") {
		t.Fatal("expected the previously installed original App")
	}
	digest := strings.Fields(string(adb("installed-sha256", "shell", "sha256sum", strings.TrimPrefix(installed, "package:"))))
	if len(digest) == 0 || digest[0] != "3e6f6b538b82874dd94c0d8cdadd69ba54d49b59d2c7eb055073892e8a4fc0e0" {
		t.Fatal("installed APK is not the approved original")
	}
	adb("force-stop-before", "shell", "am", "force-stop", "owasp.sat.agoat")
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if _, err := e.command(cleanup, "adb", "force-stop-after", "-s", serial, "shell", "am", "force-stop", "owasp.sat.agoat"); err != nil {
			t.Error(err)
		}
	}()
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	nonce := hex.EncodeToString(random)
	prefix, marker := "/probe/"+nonce+"/", "ARTEX direct HTTP verified "+nonce
	var mu sync.Mutex
	var directBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !strings.Contains(r.UserAgent(), "; wv)") {
			http.Error(w, "original App WebView only", 503)
			return
		}
		switch r.URL.Path {
		case prefix + "page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"></head><body><p id="result">Waiting</p><script>fetch(%q,{method:'POST',body:%q}).then(async r=>{if(r.status!==200)throw Error(r.status);document.getElementById('result').textContent=await r.text()}).catch(e=>document.getElementById('result').textContent='Failed: '+e)</script></body></html>`, prefix+"direct", "direct="+nonce)
		case prefix + "direct":
			body, err := io.ReadAll(io.LimitReader(r.Body, 1024))
			if err != nil || r.Method != "POST" || string(body) != "direct="+nonce {
				http.Error(w, "invalid fixture request", 400)
				return
			}
			mu.Lock()
			directBody = body
			mu.Unlock()
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, marker)
		default:
			http.Error(w, "outside fixture scope", 503)
		}
	}))
	defer server.Close()
	port := strings.TrimPrefix(server.URL, "http://127.0.0.1:")
	mapping := "tcp:" + port
	before := string(adb("reverse-before", "reverse", "--list"))
	if strings.Contains(before, " "+mapping+" ") {
		t.Fatal("fixture mapping already exists; refuse to replace it")
	}
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		out, err := e.command(cleanup, "adb", "reverse-after-owned-remove", "-s", serial, "reverse", "--remove", mapping)
		if err != nil {
			t.Errorf("owned reverse cleanup: %v %s", err, out)
		}
		out, err = e.command(cleanup, "adb", "reverse-after", "-s", serial, "reverse", "--list")
		if err != nil || string(out) != before {
			t.Errorf("device reverse mappings differ from the original: %v", err)
		}
	}()
	adb("reverse-create", "reverse", mapping, mapping)
	capture := filepath.Join(e.dir, "capture.pcapng")
	captureLog, err := os.Create(filepath.Join(e.dir, "dumpcap.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer captureLog.Close()
	captureCtx, stop := context.WithTimeout(context.Background(), 65*time.Second)
	defer stop()
	captureCommand := exec.CommandContext(captureCtx, dumpcap, "-i", captureInterface, "-p", "-f", "host 127.0.0.1 and tcp port "+port, "-a", "duration:45", "-a", "filesize:2048", "-q", "-w", capture)
	captureCommand.Stdout, captureCommand.Stderr = captureLog, captureLog
	if err := captureCommand.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- captureCommand.Wait() }()
	waited := false
	defer func() {
		if !waited {
			stop()
			select {
			case <-finished:
			case <-time.After(5 * time.Second):
				t.Error("owned capture process did not exit")
			}
		}
	}()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		select {
		case err := <-finished:
			waited = true
			t.Fatalf("capture exited before the App request: %v; see dumpcap.log", err)
		default:
		}
		if st, err := os.Stat(capture); err == nil && st.Size() > 28 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("loopback capture did not become ready")
		}
	}
	set := NewToolSet(nil, "worker")
	set.SetTaskID(42)
	var inspection actool.CoreTool
	for _, tool := range set.WorkerTools() {
		if tool.Name() == "inspect_android" {
			inspection = tool
		}
	}
	if inspection == nil {
		t.Fatal("Android workflow unavailable")
	}
	ui := &androGoatUI{t: t, ctx: ctx, tool: inspection, tc: tc, serial: serial}
	ui.run(false, map[string]any{"action": "launch", "activity": ".SplashActivity"})
	for attempt := 0; !bytes.Contains(ui.page, []byte("id/InputValidations")) && attempt < 3; attempt++ {
		ui.run(false)
	}
	ui.tap("owasp.sat.agoat:id/InputValidations")
	ui.tap("owasp.sat.agoat:id/wbUrl")
	ui.fill("owasp.sat.agoat:id/url", server.URL+prefix+"page")
	ui.run(false, ui.target("owasp.sat.agoat:id/load"))
	if !bytes.Contains(ui.page, []byte(marker)) {
		t.Fatal("unproxied original App did not visibly complete the fixture request")
	}
	ui.run(false, map[string]any{"action": "screenshot"})
	mu.Lock()
	body := bytes.Clone(directBody)
	mu.Unlock()
	if string(body) != "direct="+nonce {
		t.Fatal("direct server did not receive the exact App request")
	}
	if err := <-finished; err != nil {
		waited = true
		t.Fatalf("capture failed: %v", err)
	}
	waited = true
	packets, err := e.command(ctx, tshark, "decoded-packets", "-r", capture, "-Y", "tcp.len > 0", "-T", "fields", "-e", "ip.src", "-e", "ip.dst", "-e", "tcp.srcport", "-e", "tcp.dstport", "-e", "tcp.payload")
	if err != nil {
		t.Fatal(err)
	}
	var payload []byte
	for _, line := range strings.Split(strings.TrimSpace(string(packets)), "\n") {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		if len(fields) != 5 || fields[0] != "127.0.0.1" || fields[1] != "127.0.0.1" || (fields[2] != port && fields[3] != port) {
			t.Fatalf("capture contains packets outside the owned loopback fixture: %q", line)
		}
		data, err := hex.DecodeString(fields[4])
		if err != nil {
			t.Fatal(err)
		}
		payload = append(payload, data...)
	}
	for _, required := range []string{"POST " + prefix + "direct HTTP/1.1", "direct=" + nonce, marker} {
		if !bytes.Contains(payload, []byte(required)) {
			t.Fatalf("passive packet evidence does not contain %q", required)
		}
	}
	if err := e.save("verified-tcp-payload.bin", payload); err != nil {
		t.Fatal(err)
	}
	pcap, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.save("capture.pcapng", pcap); err != nil {
		t.Fatal(err)
	}
	e.report["workflow"] = ui.report["evidence_dir"]
	e.report["scope"] = "original App direct HTTP through an owned ADB reverse mapping; passive capture of only that host loopback port; not VPN/UID/device-wide or TLS decryption coverage"
	e.report["proxy_configured"] = false
	e.report["capture_filter"] = "host 127.0.0.1 and tcp port " + port
	e.report["observed_checks"] = []string{"original_apk_hash", "unproxied_webview", "exact_server_request", "passive_pcap_request_response", "loopback_filter_only"}
	t.Logf("unproxied App HTTP verified; pcap_bytes=%d workflow=%s", len(pcap), ui.report["evidence_dir"])
}
