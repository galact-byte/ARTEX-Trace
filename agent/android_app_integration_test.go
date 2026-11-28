package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

// The original APK is installed separately, without replacement flags. Every
// network destination, including the APK's hardcoded domains, ends at loopback.
func TestAndroidAuthorizedAndroGoatWorkflow(t *testing.T) {
	serial := os.Getenv("ARTEX_TEST_ANDROID_SERIAL")
	if serial == "" || os.Getenv("ARTEX_TEST_ANDROID_APP_APPROVED") != "1" || os.Getenv("ARTEX_TEST_ANDROID_PROXY_APPROVED") != "1" {
		t.Skip("requires an explicitly authorized AndroGoat installation and device proxy")
	}
	base, caDir := os.Getenv("ARTEX_TEST_ANDROID_EVIDENCE_DIR"), os.Getenv("ARTEX_TEST_ANDROID_CA_DIR")
	if !filepath.IsAbs(base) || !filepath.IsAbs(caDir) {
		t.Fatal("absolute evidence and explicitly trusted recording CA directories required")
	}
	work, err := os.MkdirTemp(base, "app-run-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("device=%s evidence=%s", serial, work)
	ctx, cancel := context.WithTimeout(WithRunInfo(context.Background(), RunInfo{TaskID: 42, IntentID: 7}), 240*time.Second)
	defer cancel()
	tc := &actool.ToolContext{WorkingDir: work}
	evidence, err := newClientEvidence(ctx, tc, 42, "android-app-local")
	if err != nil {
		t.Fatal(err)
	}
	evidence.report["package_id"] = "owasp.sat.agoat"
	defer func() {
		if t.Failed() {
			evidence.report["state"] = "partial"
		}
		if _, err := evidence.finish(); err != nil {
			t.Error(err)
		}
	}()
	adb := func(stem string, args ...string) []byte {
		t.Helper()
		out, err := evidence.command(ctx, "adb", stem, append([]string{"-s", serial}, args...)...)
		if err != nil {
			t.Fatalf("%s: %v: %s", stem, err, out)
		}
		return out
	}
	adb("force-stop-before", "shell", "am", "force-stop", "owasp.sat.agoat")
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := evidence.command(cleanup, "adb", "force-stop-after", "-s", serial, "shell", "am", "force-stop", "owasp.sat.agoat"); err != nil {
			t.Error(err)
		}
	}()
	installed := strings.TrimSpace(string(adb("installed-path", "shell", "pm", "path", "owasp.sat.agoat")))
	if !strings.HasPrefix(installed, "package:/data/app/") || strings.Contains(installed, "\n") {
		t.Fatal("expected one explicitly installed original APK")
	}
	digest := strings.Fields(string(adb("installed-sha256", "shell", "sha256sum", strings.TrimPrefix(installed, "package:"))))
	if len(digest) == 0 || digest[0] != "3e6f6b538b82874dd94c0d8cdadd69ba54d49b59d2c7eb055073892e8a4fc0e0" {
		t.Fatal("installed bytes differ from original AndroGoat v2.0.1 release asset")
	}
	adb("installed-metadata", "shell", "dumpsys", "package", "owasp.sat.agoat")
	nonceData := make([]byte, 8)
	if _, err := rand.Read(nonceData); err != nil {
		t.Fatal(err)
	}
	nonce := hex.EncodeToString(nonceData)
	marker := "ARTEX App workflow verified " + nonce
	prefix := "/probe/" + nonce + "/"
	origin := "https://artex-app.invalid"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case (r.Host == "demo.testfire.net" || r.Host == "owasp.org") && r.URL.Path == "/" && strings.HasPrefix(r.UserAgent(), "okhttp/"):
			fmt.Fprint(w, "ARTEX native response "+nonce)
		case r.Host == "artex-app.invalid" && r.URL.Path == prefix+"page" && strings.Contains(r.UserAgent(), "; wv)"):
			http.SetCookie(w, &http.Cookie{Name: "artex_app", Value: nonce, Path: prefix, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"></head><body><h2>ARTEX isolated App test</h2><p id="result">Waiting</p><script>fetch(%q,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({nonce:%q,action:'local-account-check'})}).then(r=>{if(!r.ok)throw Error(r.status);return r.text()}).then(t=>document.getElementById('result').textContent=t).catch(e=>document.getElementById('result').textContent='Failed: '+e)</script></body></html>`, prefix+"account", nonce)
		case r.Host == "artex-app.invalid" && r.URL.Path == prefix+"account":
			cookie, err := r.Cookie("artex_app")
			body, readErr := io.ReadAll(io.LimitReader(r.Body, 4096))
			if r.Method != "POST" || err != nil || cookie.Value != nonce || readErr != nil || !bytes.Contains(body, []byte(nonce)) {
				http.Error(w, "fixture session mismatch", 403)
				return
			}
			fmt.Fprint(w, marker)
		default:
			http.Error(w, "local fixture only", 503)
		}
	})
	plain := httptest.NewServer(handler)
	defer plain.Close()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), DNSNames: []string{"owasp.org", "cve.org", "artex-app.invalid"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, key)
	if err != nil {
		t.Fatal(err)
	}
	upstreamCA := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	secure := httptest.NewUnstartedServer(handler)
	secure.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	secure.StartTLS()
	defer secure.Close()
	routes := map[string]string{"demo.testfire.net:80": plain.Listener.Addr().String(), "owasp.org:443": secure.Listener.Addr().String(), "cve.org:443": secure.Listener.Addr().String(), "artex-app.invalid:443": secure.Listener.Addr().String()}
	connections := make(chan string, 128)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		address, allowed := routes[r.Host]
		if r.Method != "CONNECT" || !allowed {
			http.Error(w, "local CONNECT fixture only", 503)
			return
		}
		select {
		case connections <- r.Host:
		default:
		}
		remote, err := net.DialTimeout("tcp", address, time.Second)
		if err != nil {
			http.Error(w, "local upstream unavailable", 502)
			return
		}
		defer remote.Close()
		client, buffer, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		client.SetDeadline(time.Now().Add(30 * time.Second))
		remote.SetDeadline(time.Now().Add(30 * time.Second))
		buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		if err := buffer.Flush(); err != nil {
			return
		}
		done := make(chan struct{})
		go func() { io.Copy(remote, buffer); remote.Close(); close(done) }()
		io.Copy(client, remote)
		client.Close()
		<-done
	}))
	defer upstream.Close()
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	reserved.Close()
	caTarget := filepath.Join(work, "recording", "_ca")
	if err := os.MkdirAll(caTarget, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mitmproxy-ca.pem", "mitmproxy-ca-cert.pem", "mitmproxy-ca-cert.cer"} {
		data, err := os.ReadFile(filepath.Join(caDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(caTarget, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := traffic.OpenWithUpstreamCA(filepath.Join(work, "recording"), address, upstreamCA)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetUpstreamProxy(upstream.URL); err != nil {
		t.Fatal(err)
	}
	go func() { _ = store.Start() }()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("recording proxy did not listen")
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
		t.Fatal("Android inspection unavailable")
	}
	ui := &androGoatUI{t: t, ctx: ctx, tool: inspection, tc: tc, serial: serial, proxy: address}
	ui.run(false, map[string]any{"action": "launch", "activity": ".SplashActivity"})
	for attempt := 0; !bytes.Contains(ui.page, []byte("id/Traffic")) && attempt < 3; attempt++ {
		ui.run(false)
	}
	ui.tap("owasp.sat.agoat:id/InsecureStorage")
	ui.tap("owasp.sat.agoat:id/SPButton")
	username, password := "artextest"+nonce, "ArtexOnly"+nonce
	ui.fill("owasp.sat.agoat:id/userName", username)
	ui.fill("owasp.sat.agoat:id/password", password)
	ui.tap("owasp.sat.agoat:id/SPViewButton")
	if !bytes.Contains(ui.page, []byte("Username and Password are verified")) {
		t.Fatal("native save workflow did not confirm")
	}
	ui.run(false, map[string]any{"action": "screenshot"})
	preferences := adb("app-owned-preferences", "shell", "run-as", "owasp.sat.agoat", "cat", "shared_prefs/users.xml")
	if !bytes.Contains(preferences, []byte(username)) || !bytes.Contains(preferences, []byte(password)) {
		t.Fatal("expected test credentials not present in the app-owned plaintext preferences")
	}
	ui.tap("android:id/button1")
	ui.run(false, map[string]any{"action": "keyevent", "keycode": 4}, map[string]any{"action": "keyevent", "keycode": 4})
	ui.tap("owasp.sat.agoat:id/Traffic")
	httpTap, httpsTap := ui.target("owasp.sat.agoat:id/httpButton"), ui.target("owasp.sat.agoat:id/httpsButton")
	ui.run(true, httpTap, map[string]any{"action": "source"}, httpsTap, map[string]any{"action": "source"}, map[string]any{"action": "screenshot"})
	nativeReport := ui.report
	pinningTap, nativePinTap := ui.target("owasp.sat.agoat:id/PinningButton"), ui.target("owasp.sat.agoat:id/PinningButton1")
	ui.run(true, pinningTap, map[string]any{"action": "source"}, nativePinTap, map[string]any{"action": "source"})
	pid := strings.TrimSpace(string(adb("app-pid", "shell", "pidof", "owasp.sat.agoat")))
	if pid == "" || strings.ContainsAny(pid, " \r\n") {
		t.Fatal("expected one running test app process")
	}
	logs := adb("app-pinning-logcat", "logcat", "-d", "--pid="+pid, "-t", "2000")
	if !bytes.Contains(logs, []byte("Certificate pinning failure")) {
		t.Fatal("OkHttp certificate-pinning failure must be observed, not inferred from missing traffic")
	}
	var connectTargets []string
	platformTargetObserved := false
	for len(connections) > 0 {
		target := <-connections
		connectTargets = append(connectTargets, target)
		platformTargetObserved = platformTargetObserved || target == "cve.org:443"
	}
	if !platformTargetObserved {
		t.Fatal("the platform-pinned control never reached the isolated CONNECT router")
	}
	// This APK intentionally drops the native callback's IOException. Preserve
	// the observed attempt/no-HTTP boundary, not an invented pin-error message.
	evidence.report["local_connect_targets_before_webview"] = connectTargets
	ui.run(false, map[string]any{"action": "keyevent", "keycode": 4})
	ui.tap("owasp.sat.agoat:id/InputValidations")
	ui.tap("owasp.sat.agoat:id/wbUrl")
	ui.fill("owasp.sat.agoat:id/url", origin+prefix+"page")
	ui.run(true, ui.target("owasp.sat.agoat:id/load"), map[string]any{"action": "source"}, map[string]any{"action": "screenshot"})
	if !bytes.Contains(ui.page, []byte(marker)) {
		t.Fatal("embedded WebView did not visibly complete the cookie-authenticated POST")
	}
	webReport := ui.report
	for _, group := range []struct {
		origin string
		report map[string]any
		count  int
	}{{"http://demo.testfire.net", nativeReport, 1}, {"https://owasp.org", nativeReport, 1}, {origin, webReport, 2}} {
		rows, err := store.DB().QueryContext(ctx, "SELECT id FROM exchanges WHERE url LIKE ? AND status=200 ORDER BY ts,id", group.origin+"/%")
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil || len(ids) != group.count {
			t.Fatalf("%s: recorded=%d want=%d error=%v", group.origin, len(ids), group.count, err)
		}
		input, _ := json.Marshal(map[string]any{"assessment_file": filepath.ToSlash(filepath.Join(group.report["evidence_dir"].(string), "assessment.json")), "target_origin": group.origin, "traffic_ids": ids})
		result, err := ClientTrafficEvidenceTool(store).Call(ctx, input, tc)
		if err != nil || result.IsError {
			t.Fatalf("raw evidence association failed: %v %s", err, result.Flatten())
		}
		var report map[string]any
		if err := json.Unmarshal([]byte(result.Flatten()), &report); err != nil {
			t.Fatal(err)
		}
		if report["association_verified"] != false || report["identity_verified"] != false || report["capture_complete"] != false {
			t.Fatal("candidate association was incorrectly promoted to verified/comprehensive")
		}
		for _, item := range report["flows"].([]any) {
			flow := item.(map[string]any)
			stem := filepath.Join(work, report["evidence_dir"].(string), flow["artifact_stem"].(string))
			body, err := os.ReadFile(stem + ".response-body.bin")
			if err != nil || !bytes.Contains(body, []byte(nonce)) {
				t.Fatal("recording did not preserve the unique local origin response")
			}
			if flow["method"] == "POST" {
				head, err := os.ReadFile(stem + ".request-head.txt")
				if err != nil || !bytes.Contains(head, []byte("artex_app="+nonce)) || string(body) != marker {
					t.Fatal("actual app session/raw response missing")
				}
			}
		}
		t.Logf("origin=%s recorded=%d association=%s", group.origin, len(ids), report["evidence_dir"])
	}
	var pinnedRequests int
	if err := store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM exchanges WHERE url LIKE 'https://cve.org/%'").Scan(&pinnedRequests); err != nil || pinnedRequests != 0 {
		t.Fatal("platform-pinned request must not become an HTTP recording")
	}
	sum := sha256.Sum256(preferences)
	evidence.report["test_data"] = map[string]any{"username": username, "password": password, "preferences_sha256": hex.EncodeToString(sum[:])}
	evidence.report["observed_checks"] = []string{"original_apk_hash", "native_preferences_plaintext", "native_http", "native_https", "okhttp_pinning_rejected", "platform_pinned_target_attempted_without_http", "webview_cookie_post", "raw_candidate_evidence", "proxy_restored"}
	t.Logf("recorded=4 okhttp_pinning_rejected=1 platform_pinned_http_records=0 proxy_restored=true source=%s", filepath.Join(work, webReport["evidence_dir"].(string)))
}

type androGoatUI struct {
	t      *testing.T
	ctx    context.Context
	tool   actool.CoreTool
	tc     *actool.ToolContext
	serial string
	proxy  string
	page   []byte
	report map[string]any
}

func (ui *androGoatUI) run(capture bool, steps ...map[string]any) {
	ui.t.Helper()
	steps = append(steps, map[string]any{"action": "source"})
	input := map[string]any{"mode": "workflow", "serial": ui.serial, "package_id": "owasp.sat.agoat", "identity": "authorized-original-AndroGoat-local-test-data", "timeout_seconds": 40, "steps": steps}
	if capture {
		input["proxy_address"], input["proxy_change_approved"] = ui.proxy, true
	}
	raw, _ := json.Marshal(input)
	result, err := ui.tool.Call(ui.ctx, raw, ui.tc)
	if err != nil || result.IsError {
		ui.t.Fatalf("App workflow: %v %s", err, result.Flatten())
	}
	ui.report = nil
	if err := json.Unmarshal([]byte(result.Flatten()), &ui.report); err != nil {
		ui.t.Fatal(err)
	}
	if capture && (ui.report["proxy_restored"] != true || !reflect.DeepEqual(ui.report["proxy_before"], ui.report["proxy_after"])) {
		ui.t.Fatal("device proxy did not restore")
	}
	path := filepath.Join(ui.tc.WorkingDir, ui.report["evidence_dir"].(string), fmt.Sprintf("step-%02d.xml", len(steps)))
	ui.page, err = os.ReadFile(path)
	if err != nil || !bytes.Contains(ui.page, []byte(`package="owasp.sat.agoat"`)) {
		ui.t.Fatalf("actual target App page required: %s: %v", path, err)
	}
}

func (ui *androGoatUI) target(id string) map[string]any {
	ui.t.Helper()
	// Accessibility nodes are recursive; inspect every element, not just children.
	decoder := xml.NewDecoder(bytes.NewReader(ui.page))
	var bounds string
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			ui.t.Fatal(err)
		}
		node, ok := token.(xml.StartElement)
		if !ok || node.Name.Local != "node" {
			continue
		}
		var matched, candidate string
		for _, attr := range node.Attr {
			if attr.Name.Local == "resource-id" {
				matched = attr.Value
			}
			if attr.Name.Local == "bounds" {
				candidate = attr.Value
			}
		}
		if matched == id {
			if bounds != "" {
				ui.t.Fatalf("ambiguous UI target %s", id)
			}
			bounds = candidate
		}
	}
	var left, top, right, bottom int
	if n, err := fmt.Sscanf(bounds, "[%d,%d][%d,%d]", &left, &top, &right, &bottom); err != nil || n != 4 || left < 0 || top < 0 || right <= left || bottom <= top {
		ui.t.Fatalf("visible UI target %s not found: %q", id, bounds)
	}
	return map[string]any{"action": "tap", "x": (left + right) / 2, "y": (top + bottom) / 2}
}

func (ui *androGoatUI) tap(id string) {
	ui.t.Helper()
	ui.run(false, ui.target(id))
}

func (ui *androGoatUI) fill(id, value string) {
	ui.t.Helper()
	ui.run(false, ui.target(id), map[string]any{"action": "text", "text": value}, map[string]any{"action": "keyevent", "keycode": 4})
}
