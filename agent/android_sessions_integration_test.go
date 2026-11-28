package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

// This uses the original App's WebView and fixture-issued credentials, not
// synthetic requests injected into the recorder or credentials for a real user.
func TestAndroidAuthorizedAndroGoatSessions(t *testing.T) {
	serial, base := os.Getenv("ARTEX_TEST_ANDROID_SERIAL"), os.Getenv("ARTEX_TEST_ANDROID_EVIDENCE_DIR")
	if serial == "" || os.Getenv("ARTEX_TEST_ANDROID_APP_APPROVED") != "1" || os.Getenv("ARTEX_TEST_ANDROID_PROXY_APPROVED") != "1" {
		t.Skip("requires an explicitly authorized original AndroGoat installation and device proxy")
	}
	if !filepath.IsAbs(base) {
		t.Fatal("absolute, independent evidence directory required")
	}
	work, err := os.MkdirTemp(base, "sessions-run-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("device=%s evidence=%s", serial, work)
	ctx, cancel := context.WithTimeout(WithRunInfo(context.Background(), RunInfo{TaskID: 42, IntentID: 7}), 240*time.Second)
	defer cancel()
	tc := &actool.ToolContext{WorkingDir: work}
	evidence, err := newClientEvidence(ctx, tc, 42, "android-session-local")
	if err != nil {
		t.Fatal(err)
	}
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
	installed := strings.TrimSpace(string(adb("installed-path", "shell", "pm", "path", "owasp.sat.agoat")))
	if !strings.HasPrefix(installed, "package:/data/app/") || strings.Contains(installed, "\n") {
		t.Fatal("expected one previously installed original APK")
	}
	digest := strings.Fields(string(adb("installed-sha256", "shell", "sha256sum", strings.TrimPrefix(installed, "package:"))))
	if len(digest) == 0 || digest[0] != "3e6f6b538b82874dd94c0d8cdadd69ba54d49b59d2c7eb055073892e8a4fc0e0" {
		t.Fatal("installed APK differs from the approved original release")
	}
	adb("force-stop-before", "shell", "am", "force-stop", "owasp.sat.agoat")
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if _, err := evidence.command(cleanup, "adb", "force-stop-after", "-s", serial, "shell", "am", "force-stop", "owasp.sat.agoat"); err != nil {
			t.Error(err)
		}
	}()
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		t.Fatal(err)
	}
	nonce := hex.EncodeToString(nonceBytes)
	prefix, origin := "/probe/"+nonce+"/", "http://artex-sessions.invalid"
	var mu sync.Mutex
	revoked := map[string]bool{}
	serverEvents := []map[string]any{}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != "artex-sessions.invalid" || !strings.Contains(r.UserAgent(), "; wv)") || !strings.HasPrefix(r.URL.Path, prefix) {
			http.Error(w, "isolated App fixture only", 503)
			return
		}
		if role := strings.TrimPrefix(r.URL.Path, prefix+"page/"); role == "reader" || role == "admin" {
			http.SetCookie(w, &http.Cookie{Name: "artex_session", Value: nonce + "-" + role, Path: prefix, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"></head><body><p id="result">Waiting</p><script>(async()=>{const p=%q,role=%q;let me=await fetch(p+'account',{method:'POST'});let account=await me.json();let admin=await fetch(p+'admin');let forged=await fetch(p+'forged',{method:'POST',headers:{'X-Claimed-User':role==='reader'?'admin':'reader'}});let logout=await fetch(p+'logout',{method:'POST'});let expired=await fetch(p+'account',{method:'POST'});if(me.status!==200||account.subject!=='fixture-'+role||account.role!==role||admin.status!==(role==='admin'?200:403)||forged.status!==403||logout.status!==204||expired.status!==401)throw Error('session boundary mismatch');document.getElementById('result').textContent=%q+role;})().catch(e=>document.getElementById('result').textContent='Failed: '+e)</script></body></html>`, prefix, role, "ARTEX dual-session verified "+nonce+" ")
			return
		}
		cookie, cookieErr := r.Cookie("artex_session")
		role := ""
		if cookieErr == nil {
			for _, candidate := range []string{"reader", "admin"} {
				if cookie.Value == nonce+"-"+candidate {
					role = candidate
				}
			}
		}
		status := http.StatusOK
		switch {
		case role == "" || revoked[role]:
			status = http.StatusUnauthorized
			http.SetCookie(w, &http.Cookie{Name: "artex_session", Value: "", Path: prefix, MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		case r.URL.Path == prefix+"forged":
			status = http.StatusForbidden
		case r.URL.Path == prefix+"admin" && role != "admin":
			status = http.StatusForbidden
		case r.URL.Path == prefix+"logout" && r.Method == "POST":
			revoked[role] = true
			status = http.StatusNoContent
		case r.URL.Path != prefix+"account" && r.URL.Path != prefix+"admin":
			status = http.StatusNotFound
		}
		serverEvents = append(serverEvents, map[string]any{"role": role, "path": r.URL.Path, "status": status, "method": r.Method})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != http.StatusNoContent {
			_ = json.NewEncoder(w).Encode(map[string]any{"subject": "fixture-" + role, "role": role, "status": status})
		}
	}))
	defer plain.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != "artex-sessions.invalid:80" {
			http.Error(w, "isolated CONNECT fixture only", 503)
			return
		}
		remote, err := net.DialTimeout("tcp", plain.Listener.Addr().String(), time.Second)
		if err != nil {
			http.Error(w, "fixture unavailable", 502)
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
	store, err := traffic.Open(filepath.Join(work, "recording"), address)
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
			t.Fatal("recording listener did not start")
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
	ui := &androGoatUI{t: t, ctx: ctx, tool: inspection, tc: tc, serial: serial, proxy: address}
	sessionReports := map[string]map[string]any{}
	for _, role := range []string{"reader", "admin"} {
		if role == "admin" {
			adb("force-stop-between-sessions", "shell", "am", "force-stop", "owasp.sat.agoat")
		}
		ui.run(false, map[string]any{"action": "launch", "activity": ".SplashActivity"})
		for attempt := 0; !bytes.Contains(ui.page, []byte("id/InputValidations")) && attempt < 3; attempt++ {
			ui.run(false)
		}
		ui.tap("owasp.sat.agoat:id/InputValidations")
		ui.tap("owasp.sat.agoat:id/wbUrl")
		ui.fill("owasp.sat.agoat:id/url", origin+prefix+"page/"+role)
		ui.run(true, ui.target("owasp.sat.agoat:id/load"), map[string]any{"action": "source"}, map[string]any{"action": "screenshot"})
		if !bytes.Contains(ui.page, []byte("ARTEX dual-session verified "+nonce+" "+role)) {
			t.Fatalf("real App did not visibly complete %s session and rejection controls", role)
		}
		sessionReports[role] = ui.report
		t.Logf("role=%s workflow=%s", role, ui.report["evidence_dir"])
	}
	mu.Lock()
	events, err := json.MarshalIndent(serverEvents, "", "  ")
	mu.Unlock()
	if err != nil || len(serverEvents) != 10 {
		t.Fatalf("expected ten authenticated/rejected fixture requests: %s: %v", events, err)
	}
	if err := evidence.save("fixture-session-events.json", events); err != nil {
		t.Fatal(err)
	}
	var ids []string
	rows, err := store.DB().QueryContext(ctx, "SELECT id FROM exchanges WHERE url LIKE ? ORDER BY ts,id", origin+prefix+"%")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(ids) != 12 {
		t.Fatalf("expected two pages and ten account/rejection exchanges, got %d: %v", len(ids), err)
	}
	checkAndroGoatSessionEvidence(t, ctx, tc, store, sessionReports, ids, nonce, origin, prefix)
	// The two runs must not be joined using only the first workflow's time range.
	input, _ := json.Marshal(map[string]any{"assessment_file": filepath.ToSlash(filepath.Join(sessionReports["reader"]["evidence_dir"].(string), "assessment.json")), "target_origin": origin, "traffic_ids": ids})
	result, err := ClientTrafficEvidenceTool(store).Call(ctx, input, tc)
	if err != nil || !result.IsError {
		t.Fatalf("cross-session recordings must not fit the first workflow: %v %s", err, result.Flatten())
	}
	var linked map[string]any
	if err := json.Unmarshal([]byte(result.Flatten()), &linked); err != nil {
		t.Fatal(err)
	}
	if linked["identity_verified"] != false || linked["association_verified"] != false || linked["capture_complete"] != false {
		t.Fatal("cross-session candidate association was incorrectly promoted")
	}
	evidence.report["observed_checks"] = []string{"original_apk_hash", "two_real_webview_sessions", "fixture_server_account_identity", "reader_admin_separation", "forged_identity_rejected", "revoked_cookie_rejected", "raw_request_response_preserved", "cross_workflow_recordings_rejected", "proxy_restored"}
	evidence.report["recorded_business_exchanges"] = len(ids)
	evidence.report["scope"] = "controlled fixture identities only; no UID-level attribution or proof of all device traffic"
	t.Logf("recorded=%d fixture_session_events=%d identity_promotion=false", len(ids), len(serverEvents))
}
