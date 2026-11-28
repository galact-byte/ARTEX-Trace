package traffic

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	mproxy "github.com/lqqyt2423/go-mitmproxy/proxy"
)

func startTLSRecordingProxy(t *testing.T, tr *Traffic) *http.Client {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- tr.Start() }()
	t.Cleanup(func() {
		if err := tr.Close(); err != nil {
			t.Error(err)
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("proxy did not stop")
		}
	})
	ready := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		conn, err := net.DialTimeout("tcp", tr.addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			ready = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ready {
		t.Fatal("proxy did not listen")
	}
	roots := x509.NewCertPool()
	ca := tr.proxy.GetCertificate()
	roots.AddCert(&ca)
	proxyURL, err := url.Parse(tr.ProxyAddr())
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "example.com"}, DisableKeepAlives: true}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

func reserveTLSProxyAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return address
}

func testUpstreamCertificate(t *testing.T, wrongHost, expired bool) ([]byte, tls.Certificate) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	rootDER, err := x509.CreateCertificate(rand.Reader, root, root, public, key)
	if err != nil {
		t.Fatal(err)
	}
	root, err = x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if wrongHost {
		leaf.IPAddresses = nil
		leaf.DNSNames = []string{"different.invalid"}
	}
	if expired {
		leaf.NotAfter = time.Now().Add(-time.Minute)
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, root, public, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER}), tls.Certificate{Certificate: [][]byte{leafDER, rootDER}, PrivateKey: key}
}

func TestRecordingProxyRejectsUntrustedUpstream(t *testing.T) {
	var hits atomic.Int32
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); io.WriteString(w, "private origin") }))
	defer origin.Close()
	tr, err := Open(t.TempDir(), reserveTLSProxyAddress(t))
	if err != nil {
		t.Fatal(err)
	}
	client := startTLSRecordingProxy(t, tr)
	for attempt := 0; attempt < 2; attempt++ {
		resp, err := client.Get(origin.URL)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				t.Errorf("untrusted upstream was accepted on attempt %d", attempt+1)
			}
		}
	}
	if hits.Load() != 0 {
		t.Errorf("untrusted origin received %d requests", hits.Load())
	}
	tr.pass.Range(func(key, value any) bool { t.Errorf("certificate failure enabled passthrough: %v", key); return true })
}

func TestRecordingProxyExplicitUpstreamCA(t *testing.T) {
	for _, name := range []string{"trusted", "trusted-no-sni", "wrong-host", "forged-sni", "expired", "separate-instance"} {
		t.Run(name, func(t *testing.T) {
			ca, certificate := testUpstreamCertificate(t, name == "wrong-host" || name == "forged-sni", name == "expired")
			var hits atomic.Int32
			origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); io.WriteString(w, "trusted origin") }))
			origin.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}}
			origin.StartTLS()
			defer origin.Close()
			tr, err := OpenWithUpstreamCA(t.TempDir(), reserveTLSProxyAddress(t), ca)
			if err != nil {
				t.Fatal(err)
			}
			client := startTLSRecordingProxy(t, tr)
			if name == "trusted-no-sni" {
				client.Transport.(*http.Transport).TLSClientConfig.ServerName = ""
			} else if name == "forged-sni" {
				client.Transport.(*http.Transport).TLSClientConfig.ServerName = "different.invalid"
			}
			resp, err := client.Get(origin.URL)
			wantOK := name == "trusted" || name == "trusted-no-sni" || name == "separate-instance"
			if wantOK {
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				if err != nil || resp.StatusCode != 200 || string(body) != "trusted origin" {
					t.Fatalf("trusted response: status=%d body=%q err=%v", resp.StatusCode, body, err)
				}
			} else {
				if err == nil {
					resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 300 {
						t.Fatal("invalid certificate accepted")
					}
				}
				if hits.Load() != 0 {
					t.Fatal("invalid origin received a request")
				}
			}
			if name == "separate-instance" {
				other, err := Open(t.TempDir(), reserveTLSProxyAddress(t))
				if err != nil {
					t.Fatal(err)
				}
				before := hits.Load()
				resp, err := startTLSRecordingProxy(t, other).Get(origin.URL)
				if err == nil {
					resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 300 {
						t.Fatal("custom CA leaked to another instance")
					}
				}
				if hits.Load() != before {
					t.Fatal("custom CA leaked to unconfigured proxy")
				}
			}
		})
	}
}

func TestRecordingProxyRejectsInvalidUpstreamCA(t *testing.T) {
	ca, leaf := testUpstreamCertificate(t, false, false)
	for _, data := range [][]byte{nil, []byte(" \n\t"), []byte("not PEM"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Certificate[0]}), append(append([]byte{}, ca...), []byte("corrupt tail")...)} {
		tr, err := OpenWithUpstreamCA(t.TempDir(), reserveTLSProxyAddress(t), data)
		if tr != nil {
			tr.Close()
		}
		if err == nil {
			t.Errorf("invalid CA accepted: %q", data)
		}
	}
}

func TestRecordingProxySecureWebSocketTrust(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		t.Run(fmt.Sprint(trusted), func(t *testing.T) {
			ca, certificate := testUpstreamCertificate(t, false, false)
			var hits atomic.Int32
			origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				upgrader := websocket.Upgrader{}
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				conn.WriteMessage(websocket.TextMessage, []byte("verified WSS"))
			}))
			origin.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}}
			origin.StartTLS()
			defer origin.Close()
			var tr *Traffic
			var err error
			if trusted {
				tr, err = OpenWithUpstreamCA(t.TempDir(), reserveTLSProxyAddress(t), ca)
			} else {
				tr, err = Open(t.TempDir(), reserveTLSProxyAddress(t))
			}
			if err != nil {
				t.Fatal(err)
			}
			client := startTLSRecordingProxy(t, tr)
			transport := client.Transport.(*http.Transport)
			config := transport.TLSClientConfig.Clone()
			config.ServerName = ""
			dialer := websocket.Dialer{Proxy: transport.Proxy, TLSClientConfig: config, HandshakeTimeout: 5 * time.Second}
			conn, _, err := dialer.Dial("wss"+strings.TrimPrefix(origin.URL, "https"), nil)
			if !trusted {
				if conn != nil {
					conn.Close()
					t.Fatal("untrusted WSS accepted")
				}
				if err == nil || hits.Load() != 0 {
					t.Fatalf("untrusted WSS: err=%v hits=%d", err, hits.Load())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			_, message, err := conn.ReadMessage()
			if err != nil || string(message) != "verified WSS" {
				t.Fatalf("WSS message=%q err=%v", message, err)
			}
		})
	}
}

func TestRecordingProxyHTTPSUpstreamProxyTrust(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		t.Run(fmt.Sprint(trusted), func(t *testing.T) {
			ca, certificate := testUpstreamCertificate(t, false, false)
			var hits atomic.Int32
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); io.WriteString(w, "verified egress") }))
			defer origin.Close()
			upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "CONNECT" || r.Host != origin.Listener.Addr().String() {
					http.Error(w, "fixture target only", 403)
					return
				}
				remote, err := net.DialTimeout("tcp", r.Host, time.Second)
				if err != nil {
					http.Error(w, "unavailable", 502)
					return
				}
				defer remote.Close()
				conn, buffer, err := w.(http.Hijacker).Hijack()
				if err != nil {
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				remote.SetDeadline(time.Now().Add(5 * time.Second))
				buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
				buffer.Flush()
				done := make(chan struct{})
				go func() { io.Copy(remote, buffer); remote.Close(); close(done) }()
				io.Copy(conn, remote)
				conn.Close()
				<-done
			}))
			upstream.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}}
			upstream.StartTLS()
			defer upstream.Close()
			var tr *Traffic
			var err error
			if trusted {
				tr, err = OpenWithUpstreamCA(t.TempDir(), reserveTLSProxyAddress(t), ca)
			} else {
				tr, err = Open(t.TempDir(), reserveTLSProxyAddress(t))
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := tr.SetUpstreamProxy(upstream.URL); err != nil {
				tr.Close()
				t.Fatal(err)
			}
			client := startTLSRecordingProxy(t, tr)
			resp, err := client.Get(origin.URL)
			if !trusted {
				if err == nil {
					resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 300 {
						t.Fatal("untrusted HTTPS proxy accepted")
					}
				}
				if hits.Load() != 0 {
					t.Fatal("request reached origin through untrusted proxy")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != 200 || string(body) != "verified egress" {
				t.Fatalf("HTTPS proxy response=%q status=%d err=%v", body, resp.StatusCode, err)
			}
		})
	}
}

func TestRecordingCertificateErrorsNeverEnablePassthrough(t *testing.T) {
	for _, err := range []error{x509.UnknownAuthorityError{Cert: &x509.Certificate{}}, x509.HostnameError{Certificate: &x509.Certificate{}, Host: "target.invalid"}, x509.CertificateInvalidError{Cert: &x509.Certificate{}, Reason: x509.Expired}} {
		tr := &Traffic{}
		tr.maybePassthrough(&mproxy.Flow{Request: &mproxy.Request{URL: &url.URL{Host: "target.invalid:443"}}}, fmt.Errorf("http2 upstream failure: %w", err))
		if _, ok := tr.pass.Load("target.invalid"); ok {
			t.Errorf("certificate failure was downgraded to passthrough: %v", err)
		}
	}
}
