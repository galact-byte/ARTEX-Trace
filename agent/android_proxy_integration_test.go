package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

// Explicit opt-in: temporarily changes only the named authorized device's proxy.
// All upstream connections terminate at a loopback fixture; no public target is contacted.
func TestAndroidAuthorizedBrowserTrafficIsRecordedAndLinked(t *testing.T) {
	testAndroidAuthorizedBrowserTraffic(t, false)
}

func TestAndroidAuthorizedBrowserHTTPSTrafficIsRecordedAndLinked(t *testing.T) {
	if os.Getenv("ARTEX_TEST_ANDROID_CA_DIR") == "" {
		t.Skip("requires an explicitly trusted test CA directory")
	}
	testAndroidAuthorizedBrowserTraffic(t, true)
}

func testAndroidAuthorizedBrowserTraffic(t *testing.T, useTLS bool) {
	t.Helper()
	serial := os.Getenv("ARTEX_TEST_ANDROID_SERIAL")
	if serial == "" || os.Getenv("ARTEX_TEST_ANDROID_PROXY_APPROVED") != "1" {
		t.Skip("requires an explicitly selected device and ARTEX_TEST_ANDROID_PROXY_APPROVED=1")
	}
	base := os.Getenv("ARTEX_TEST_ANDROID_EVIDENCE_DIR")
	if !filepath.IsAbs(base) {
		t.Fatal("evidence directory must be absolute")
	}
	work, err := os.MkdirTemp(base, "proxy-run-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("device=%s evidence=%s", serial, work)
	ctx, cancel := context.WithTimeout(WithRunInfo(context.Background(), RunInfo{TaskID: 42, IntentID: 7}), 90*time.Second)
	defer cancel()
	nonceBytes := make([]byte, 12)
	if _, err := rand.Read(nonceBytes); err != nil {
		t.Fatal(err)
	}
	nonce := hex.EncodeToString(nonceBytes)
	prefix := "/probe/" + nonce + "/"
	host := "192.0.2.1"
	origin := "http://" + host
	connectHost := host + ":80"
	marker := "ARTEX Android HTTP capture verified"
	if useTLS {
		// A reserved hostname supplies SNI without any device DNS/hosts change.
		// The upstream CONNECT fixture below resolves it only to the local server.
		host = "artex-capture.invalid"
		origin = "https://" + host
		connectHost = host + ":443"
		marker = "ARTEX Android HTTPS capture verified"
	}
	originHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || !strings.HasPrefix(r.URL.Path, prefix) {
			http.Error(w, "local test upstream only", 503)
			return
		}
		if (r.TLS != nil) != useTLS {
			http.Error(w, "upstream transport mismatch", 400)
			return
		}
		if !strings.Contains(r.UserAgent(), "Android") || !strings.Contains(r.UserAgent(), "Chrome/") {
			http.Error(w, "native Android browser required", 400)
			return
		}
		switch r.URL.Path {
		case prefix + "page":
			http.SetCookie(w, &http.Cookie{Name: "artex_test", Value: nonce, Path: prefix, HttpOnly: true, Secure: useTLS, SameSite: http.SameSiteStrictMode})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html><head><title>ARTEX device proxy test</title><meta name="viewport" content="width=device-width, initial-scale=1"></head><body><h1>ARTEX local device test</h1><p id="result">Waiting for request</p><script>fetch(%q,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({nonce:%q,action:'account-check'})}).then(r=>{if(!r.ok)throw Error(r.status);return r.text()}).then(t=>document.getElementById('result').textContent=t).catch(e=>document.getElementById('result').textContent='Request failed: '+e)</script></body></html>`, prefix+"account", nonce)
		case prefix + "account":
			cookie, err := r.Cookie("artex_test")
			body, readErr := io.ReadAll(io.LimitReader(r.Body, 4096))
			if r.Method != "POST" || err != nil || cookie.Value != nonce || readErr != nil || !bytes.Contains(body, []byte(nonce)) {
				http.Error(w, "fixture session/body mismatch", 403)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprint(w, marker)
		default:
			http.NotFound(w, r)
		}
	})
	var originServer *httptest.Server
	var upstreamCA []byte
	if useTLS {
		public, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), DNSNames: []string{host}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, err := x509.CreateCertificate(rand.Reader, template, template, public, key)
		if err != nil {
			t.Fatal(err)
		}
		upstreamCA = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		if err := os.WriteFile(filepath.Join(work, "upstream-ca.pem"), upstreamCA, 0600); err != nil {
			t.Fatal(err)
		}
		originServer = httptest.NewUnstartedServer(originHandler)
		originServer.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
		originServer.StartTLS()
	} else {
		originServer = httptest.NewServer(originHandler)
	}
	defer originServer.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != connectHost {
			http.Error(w, "local CONNECT fixture only", 503)
			return
		}
		remote, err := net.DialTimeout("tcp", originServer.Listener.Addr().String(), time.Second)
		if err != nil {
			http.Error(w, "local origin unavailable", 502)
			return
		}
		defer remote.Close()
		client, buffer, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		client.SetDeadline(time.Now().Add(60 * time.Second))
		remote.SetDeadline(time.Now().Add(60 * time.Second))
		if _, err := buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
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
	if useTLS {
		caDir := os.Getenv("ARTEX_TEST_ANDROID_CA_DIR")
		if !filepath.IsAbs(caDir) {
			t.Fatal("test CA directory must be absolute")
		}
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
	}
	var store *traffic.Traffic
	if useTLS {
		store, err = traffic.OpenWithUpstreamCA(filepath.Join(work, "recording"), address, upstreamCA)
	} else {
		store, err = traffic.Open(filepath.Join(work, "recording"), address)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetUpstreamProxy(upstream.URL); err != nil {
		t.Fatal(err)
	}
	proxyDone := make(chan error, 1)
	go func() { proxyDone <- store.Start() }()
	ready := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			ready = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		t.Fatal("recording proxy did not listen")
	}
	if useTLS {
		// Establish an independent certificate-chain control. Device browser
		// acceptance alone does not prove that it enforced CA trust.
		proxyURL, err := url.Parse("http://" + address)
		if err != nil {
			t.Fatal(err)
		}
		pool := x509.NewCertPool()
		transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: &tls.Config{RootCAs: pool}}
		client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
		controlURL := origin + "/trust-control/" + nonce
		resp, err := client.Get(controlURL)
		if resp != nil {
			resp.Body.Close()
		}
		transport.CloseIdleConnections()
		var authorityError x509.UnknownAuthorityError
		if !errors.As(err, &authorityError) {
			t.Fatalf("untrusted CA control did not reject certificate: %v", err)
		}
		caPEM, err := os.ReadFile(filepath.Join(os.Getenv("ARTEX_TEST_ANDROID_CA_DIR"), "mitmproxy-ca-cert.pem"))
		if err != nil || !pool.AppendCertsFromPEM(caPEM) {
			t.Fatal("test CA cannot be loaded for trusted TLS control")
		}
		trustedTransport := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: &tls.Config{RootCAs: pool}}
		defer trustedTransport.CloseIdleConnections()
		client.Transport = trustedTransport
		resp, err = client.Get(controlURL)
		if err != nil {
			t.Fatalf("trusted TLS control failed: %v", err)
		}
		resp.Body.Close()
		if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 || resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatal("trusted TLS control did not reach the path-restricted local fixture")
		}
		t.Log("independent TLS controls: untrusted CA rejected; explicit CA verified")
		if os.Getenv("ARTEX_TEST_ANDROID_CURL_CONTROL") == "1" {
			func() {
				_, port, err := net.SplitHostPort(address)
				if err != nil {
					t.Fatal(err)
				}
				endpoint := "tcp:" + port
				out, err := exec.CommandContext(ctx, "adb", "-s", serial, "reverse", "--no-rebind", endpoint, endpoint).CombinedOutput()
				if err != nil {
					t.Fatalf("curl control reverse: %v: %s", err, out)
				}
				defer func() {
					cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					out, err := exec.CommandContext(cleanupCtx, "adb", "-s", serial, "reverse", "--remove", endpoint).CombinedOutput()
					if err != nil {
						t.Errorf("curl control reverse cleanup: %v: %s", err, out)
					}
				}()
				command := "curl --verbose --connect-timeout 3 --max-time 8 --proxy " + androidShellQuote("http://"+address) + " " + androidShellQuote(controlURL)
				out, err = exec.CommandContext(ctx, "adb", "-s", serial, "shell", command).CombinedOutput()
				if writeErr := os.WriteFile(filepath.Join(work, "device-curl-untrusted.log"), out, 0600); writeErr != nil {
					t.Fatal(writeErr)
				}
				var exitError *exec.ExitError
				if !errors.As(err, &exitError) || exitError.ExitCode() != 60 || !bytes.Contains(out, []byte("unable to get local issuer certificate")) {
					t.Fatalf("device curl did not reject the removed CA by certificate authority: %v: %s", err, out)
				}
				t.Log("device curl rejected removed CA: exit 60, unable to get local issuer certificate")
				remoteCA := "/data/local/tmp/artex-curl-ca-" + nonce + ".pem"
				out, err = exec.CommandContext(ctx, "adb", "-s", serial, "shell", "test ! -e "+androidShellQuote(remoteCA)).CombinedOutput()
				if err != nil {
					t.Fatalf("curl CA path already exists or cannot be checked: %v: %s", err, out)
				}
				defer func() {
					cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					out, err := exec.CommandContext(cleanupCtx, "adb", "-s", serial, "shell", "rm", "-f", remoteCA).CombinedOutput()
					if err != nil {
						t.Errorf("curl CA cleanup: %v: %s", err, out)
					}
				}()
				out, err = exec.CommandContext(ctx, "adb", "-s", serial, "push", filepath.Join(os.Getenv("ARTEX_TEST_ANDROID_CA_DIR"), "mitmproxy-ca-cert.pem"), remoteCA).CombinedOutput()
				if err != nil {
					t.Fatalf("curl CA push: %v: %s", err, out)
				}
				command += " --cacert " + androidShellQuote(remoteCA) + " --write-out " + androidShellQuote("ARTEX_TLS_CONTROL:%{http_code}:%{ssl_verify_result}")
				out, err = exec.CommandContext(ctx, "adb", "-s", serial, "shell", command).CombinedOutput()
				if writeErr := os.WriteFile(filepath.Join(work, "device-curl-trusted.log"), out, 0600); writeErr != nil {
					t.Fatal(writeErr)
				}
				if err != nil || !bytes.Contains(out, []byte("ARTEX_TLS_CONTROL:503:0")) {
					t.Fatalf("device curl explicit CA verification failed: %v: %s", err, out)
				}
				t.Log("device curl explicit CA verified: HTTP 503 path restriction, ssl_verify_result=0; upstream strict validation enabled")
			}()
		}
	}
	// Stop only the browser used by this test; never clear its application data.
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(stopCtx, "adb", "-s", serial, "shell", "am", "force-stop", "com.android.chromium").CombinedOutput()
		if err != nil {
			t.Errorf("browser cleanup: %v: %s", err, out)
		}
	}()
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	var inspection actool.CoreTool
	for _, candidate := range ts.WorkerTools() {
		if candidate.Name() == "inspect_android" {
			inspection = candidate
		}
	}
	if inspection == nil {
		t.Fatal("Android inspection missing")
	}
	tc := &actool.ToolContext{WorkingDir: work}
	call := func(tool actool.CoreTool, input map[string]any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(input)
		result, err := tool.Call(ctx, raw, tc)
		if err != nil {
			t.Fatal(err)
		}
		var report map[string]any
		if err := json.Unmarshal([]byte(result.Flatten()), &report); err != nil {
			t.Fatalf("tool result: %s", result.Flatten())
		}
		if result.IsError {
			t.Fatalf("incomplete operation; evidence=%s result=%s", work, result.Flatten())
		}
		return report
	}
	input := map[string]any{"mode": "workflow", "serial": serial, "identity": "authorized-local-browser-fixture", "package_id": "com.android.chromium", "proxy_address": address, "proxy_change_approved": true, "timeout_seconds": 60, "steps": []map[string]any{{"action": "open_url", "url": origin + prefix + "page"}, {"action": "source"}, {"action": "source"}, {"action": "screenshot"}}}
	report := call(inspection, input)
	initialSource := filepath.Join(work, report["evidence_dir"].(string), "step-03.xml")
	initialPage, err := os.ReadFile(initialSource)
	if err != nil {
		t.Fatal(err)
	}
	// Chromium asks before opening plain HTTP. Confirm only this local HTTP
	// fixture; never click through a TLS certificate error or disable checks.
	if bytes.Contains(initialPage, []byte("网站不支持 HTTPS")) && bytes.Contains(initialPage, []byte("192.0.2.1"+prefix+"page")) {
		if report["proxy_restored"] != true {
			t.Fatal("initial navigation did not restore the proxy")
		}
		decoder := xml.NewDecoder(bytes.NewReader(initialPage))
		var bounds string
		for {
			token, err := decoder.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			start, ok := token.(xml.StartElement)
			if !ok || start.Name.Local != "node" {
				continue
			}
			var text, nodeBounds string
			for _, attr := range start.Attr {
				switch attr.Name.Local {
				case "text":
					text = attr.Value
				case "bounds":
					nodeBounds = attr.Value
				}
			}
			if text == "继续访问网站" {
				if bounds != "" {
					t.Fatal("ambiguous HTTP-only confirmation")
				}
				bounds = nodeBounds
			}
		}
		var left, top, right, bottom int
		if n, err := fmt.Sscanf(bounds, "[%d,%d][%d,%d]", &left, &top, &right, &bottom); err != nil || n != 4 || left < 0 || top < 0 || right <= left || bottom <= top {
			t.Fatalf("HTTP-only confirmation unavailable: %q", bounds)
		}
		input["steps"] = []map[string]any{{"action": "tap", "x": (left + right) / 2, "y": (top + bottom) / 2}, {"action": "source"}, {"action": "source"}, {"action": "screenshot"}}
		report = call(inspection, input)
	}
	if report["proxy_restored"] != true || !reflect.DeepEqual(report["proxy_before"], report["proxy_after"]) || report["capture_complete"] != false {
		t.Fatalf("proxy lifecycle or certainty mismatch: %s", work)
	}
	var ids []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		rows, err := store.DB().QueryContext(ctx, "SELECT id FROM exchanges WHERE url LIKE ? AND status=200 ORDER BY ts,id", origin+prefix+"%")
		if err != nil {
			t.Fatal(err)
		}
		ids = nil
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) >= 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(ids) != 2 {
		t.Fatalf("expected actual browser page+authenticated POST, captured %d; evidence=%s", len(ids), work)
	}
	sourcePath := filepath.Join(work, report["evidence_dir"].(string), "step-03.xml")
	page, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(page, []byte(marker)) {
		t.Fatalf("browser did not visibly finish local workflow; source=%s", sourcePath)
	}
	associated := call(ClientTrafficEvidenceTool(store), map[string]any{"assessment_file": filepath.ToSlash(filepath.Join(report["evidence_dir"].(string), "assessment.json")), "target_origin": origin, "traffic_ids": ids})
	if associated["association_verified"] != false || associated["identity_verified"] != false || associated["capture_complete"] != false {
		t.Fatal("candidate evidence was incorrectly promoted to complete/verified")
	}
	associationDir := filepath.Join(work, associated["evidence_dir"].(string))
	postFound := false
	for _, item := range associated["flows"].([]any) {
		flow := item.(map[string]any)
		if flow["method"] != "POST" {
			continue
		}
		postFound = true
		stem := flow["artifact_stem"].(string)
		head, err := os.ReadFile(filepath.Join(associationDir, stem+".request-head.txt"))
		if err != nil {
			t.Fatal(err)
		}
		response, err := os.ReadFile(filepath.Join(associationDir, stem+".response-body.bin"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(head, []byte("artex_test="+nonce)) || string(response) != marker {
			t.Fatal("actual session/raw response missing from linked evidence")
		}
	}
	if !postFound {
		t.Fatal("no actual application POST in evidence")
	}
	t.Logf("recorded=%d proxy_restored=true source=%s association=%s", len(ids), sourcePath, associationDir)
}
