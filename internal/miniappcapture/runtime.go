package miniappcapture

import (
	"bytes"
	"context"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed recorder.jar
var recorderJar []byte

type Environment struct {
	Java    string `json:"java"`
	BurpJar string `json:"burp_jar"`
	Source  string `json:"mihomo_source"`
	Pipe    string `json:"-"`
}

func LoadEnvironment(base string) (Environment, error) {
	var e Environment
	data, err := os.ReadFile(filepath.Join(base, "tools", "miniapp", "runtime.json"))
	if err == nil {
		if len(data) > 16*1024 {
			return e, errors.New("采集运行环境描述超过16 KiB")
		}
		if err := json.Unmarshal(data, &e); err != nil {
			return e, errors.New("采集运行环境描述无效")
		}
	} else if !os.IsNotExist(err) {
		return e, err
	}
	if e.Java == "" {
		e.Java, _ = exec.LookPath("java")
	}
	if e.BurpJar == "" {
		e.BurpJar = os.Getenv("ARTEX_MINIAPP_BURP_JAR")
	}
	if e.Source == "" {
		root, err := os.UserConfigDir()
		if err != nil {
			return e, err
		}
		e.Source = filepath.Join(root, "mihomo-party", "work", "config.yaml")
	}
	for _, p := range []string{e.Java, e.BurpJar, e.Source} {
		s, err := os.Stat(p)
		if err != nil || !s.Mode().IsRegular() {
			return e, errors.New("需要已有Java、Burp及Mihomo运行配置；不自动下载或安装")
		}
	}
	e.Pipe, err = DiscoverPipe()
	return e, err
}

type BurpRecorder struct {
	Env     Environment
	Dir     string
	Domains []string
	Port    int
	command *exec.Cmd
	log     *os.File
	done    chan error
}

func (r *BurpRecorder) Start(ctx context.Context) error {
	if err := ValidateDomains(r.Domains); err != nil {
		return err
	}
	if err := preferencesAvailable(); err != nil {
		return err
	}
	preferences, err := snapshotPreferences(r.Dir)
	if err != nil {
		return err
	}
	defer os.Remove(preferences)
	if r.Port < 1024 || r.Port > 65535 {
		return errors.New("采集监听端口无效")
	}
	if err := os.MkdirAll(filepath.Join(r.Dir, "runtime-tmp"), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "recorder.jar"), recorderJar, 0600); err != nil {
		return err
	}
	// Disable default listeners before the extension explicitly opens one on loopback.
	initial := []byte(`{"proxy":{"request_listeners":[]}}`)
	if err := os.WriteFile(filepath.Join(r.Dir, "burp-config.json"), initial, 0600); err != nil {
		return err
	}
	r.log, err = os.OpenFile(filepath.Join(r.Dir, "recorder.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	args := []string{"-Xmx512m", "-Djava.awt.headless=true", "-Djava.util.prefs.PreferencesFactory=ReadOnlyPreferencesFactory", "-Dartex.capture.preferences=" + preferences, "-Duser.language=en", "-Duser.country=US", "-Duser.home=" + r.Dir, "-Djava.io.tmpdir=" + filepath.Join(r.Dir, "runtime-tmp"), "-Dartex.capture.dir=" + r.Dir, "-Dartex.capture.domains=" + strings.Join(r.Domains, ","), fmt.Sprintf("-Dartex.capture.port=%d", r.Port), "-cp", filepath.Join(r.Dir, "recorder.jar") + string(os.PathListSeparator) + r.Env.BurpJar, "burp.StartBurp", "--use-defaults", "--disable-auto-update", "--disable-extensions", "--data-dir=" + filepath.Join(r.Dir, "burp-data"), "--config-file=" + filepath.Join(r.Dir, "burp-config.json"), "--developer-extension-class-name=BurpExtender"}
	r.command = exec.Command(r.Env.Java, args...)
	hideCommand(r.command)
	r.command.Stdout = r.log
	r.command.Stderr = r.log
	if err := r.command.Start(); err != nil {
		return err
	}
	r.done = make(chan error, 1)
	go func() { r.done <- r.command.Wait() }()
	timer := time.NewTimer(120 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-r.done:
			r.done = nil
			return fmt.Errorf("被动采集运行时提前结束: %v", err)
		case <-timer.C:
			return errors.New("被动采集运行时启动超时；未修改分流")
		case <-ticker.C:
			if _, err := os.Stat(filepath.Join(r.Dir, "extension-ready.txt")); err == nil {
				if err := r.verifyListener(); err != nil {
					return err
				}
				if err := verifyExistingCA(ctx, r.Port); err == nil {
					return nil
				}
			}
		}
	}
}
func (r *BurpRecorder) verifyListener() error {
	data, err := os.ReadFile(filepath.Join(r.Dir, "listener-config.json"))
	if err != nil {
		return err
	}
	var c struct {
		Proxy struct {
			Listeners []struct {
				Mode    string `json:"listen_mode"`
				Port    int    `json:"listener_port"`
				Running bool   `json:"running"`
			} `json:"request_listeners"`
		} `json:"proxy"`
	}
	if json.Unmarshal(data, &c) != nil || len(c.Proxy.Listeners) != 1 {
		return errors.New("无法验证采集监听器的唯一性")
	}
	p := c.Proxy.Listeners[0]
	if p.Mode != "loopback_only" || p.Port != r.Port || !p.Running {
		return errors.New("采集监听器不满足唯一回环地址要求")
	}
	return nil
}
func verifyExistingCA(ctx context.Context, port int) error {
	proxy, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://burp/cert", nil)
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return errors.New("无法读取本机采集CA")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 64*1024+1))
	if err != nil {
		return err
	}
	cert, err := x509.ParseCertificate(data)
	if err != nil {
		return errors.New("采集CA不是有效DER证书")
	}
	if !cert.IsCA || !bytes.Equal(cert.RawIssuer, cert.RawSubject) || cert.CheckSignatureFrom(cert) != nil {
		return errors.New("采集CA不是自签名根证书")
	}
	if _, err := cert.Verify(x509.VerifyOptions{KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		return errors.New("采集CA不在既有受信任根中；不会新增证书")
	}
	return nil
}
func (r *BurpRecorder) Stop() error {
	var err error
	if r.done != nil {
		if r.command.Process != nil {
			_ = r.command.Process.Kill()
		}
		select {
		case <-r.done:
		case <-time.After(5 * time.Second):
			err = errors.New("本任务采集子进程尚未退出")
		}
		r.done = nil
	}
	if r.log != nil {
		err = errors.Join(err, r.log.Close())
		r.log = nil
	}
	return err
}
func FreePort() (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}
