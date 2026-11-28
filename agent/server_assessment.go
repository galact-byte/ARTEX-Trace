package agent

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	actool "github.com/Autumn-27/norma/tool"
)

type serverInspectionInput struct {
	Mode           string `json:"mode"`
	Target         string `json:"target"`
	Ports          string `json:"ports"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	User           string `json:"user"`
	SSHPort        int    `json:"ssh_port"`
	IdentityFile   string `json:"identity_file"`
	KnownHostsFile string `json:"known_hosts_file"`
	HostPlatform   string `json:"host_platform"`
}

func (t *ToolSet) serverInspection() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "inspect_server",
		Description: "服务器检查：services 用现有 Nmap 做指定单主机 TCP 端口/服务识别；host 用已有 SSH 密钥和已信任主机记录采集只读主机配置、账号、权限与补丁清单。保留原始输出、哈希和任务归属；服务版本或配置观测不等于已复验漏洞。不安装软件、不自动信任主机、不接受任意脚本。需要操作审批。",
		Schema: obj(map[string]any{
			"mode":             map[string]any{"type": "string", "enum": []any{"services", "host"}},
			"target":           map[string]any{"type": "string", "description": "已授权范围内的单个 IP 或主机名，不接受 URL、网段或选项"},
			"ports":            map[string]any{"type": "string", "description": "services 必填，逗号分隔的 TCP 端口或范围，例如 22,80,443,8000-8100"},
			"timeout_seconds":  map[string]any{"type": "integer", "minimum": 1, "maximum": 600, "description": "总超时，默认 120 秒"},
			"user":             map[string]any{"type": "string", "description": "host 必填，已有 SSH 登录账号"},
			"ssh_port":         map[string]any{"type": "integer", "minimum": 1, "maximum": 65535},
			"identity_file":    map[string]any{"type": "string", "description": "host 必填，已有私钥文件绝对路径；不读取或回显密钥内容"},
			"known_hosts_file": map[string]any{"type": "string", "description": "host 必填，已由用户核对主机密钥的 known_hosts 绝对路径，不自动新增信任"},
			"host_platform":    map[string]any{"type": "string", "enum": []any{"linux", "windows"}, "description": "host 的远端系统，默认 linux；Windows 需要已有 PowerShell/SSH"},
		}, "mode", "target"),
		Run: func(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			var req serverInspectionInput
			if err := json.Unmarshal(in, &req); err != nil {
				return actool.Errorf("检查参数无效: " + err.Error()), nil
			}
			program, args, stdin, err := req.command()
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			ri := RunInfoFrom(ctx)
			taskID := t.taskID
			if taskID == 0 {
				taskID = ri.TaskID
			}
			if taskID <= 0 || (ri.TaskID > 0 && ri.TaskID != taskID) || tc == nil || !filepath.IsAbs(tc.WorkingDir) {
				return actool.Errorf("inspect_server 需要任务上下文和任务工作目录"), nil
			}
			body, err := executeServerInspection(ctx, req, program, args, stdin, tc, taskID, ri.IntentID)
			if err != nil {
				return actool.Errorf("服务器检查证据保存失败: " + err.Error()), nil
			}
			res, err := jsonResult(body)
			res.IsError = body["state"] != "observed"
			return res, err
		},
	})
}

var inspectionName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

func (r *serverInspectionInput) command() (string, []string, string, error) {
	if !validInspectionHost(r.Target) {
		return "", nil, "", fmt.Errorf("target 必须是单个 IP 或主机名")
	}
	if r.TimeoutSeconds == 0 {
		r.TimeoutSeconds = 120
	}
	if r.TimeoutSeconds < 1 || r.TimeoutSeconds > 600 {
		return "", nil, "", fmt.Errorf("timeout_seconds 必须在 1–600 之间")
	}
	switch r.Mode {
	case "services":
		if !validInspectionPorts(r.Ports) {
			return "", nil, "", fmt.Errorf("services 需要有效的 TCP 端口列表（1–65535）")
		}
		args := []string{"-sT", "-sV", "--version-light", "-Pn", "-n", "--host-timeout", strconv.Itoa(r.TimeoutSeconds) + "s", "-p", r.Ports, "-oX", "-", "--", r.Target}
		if ip := net.ParseIP(r.Target); ip != nil && ip.To4() == nil {
			args = append([]string{"-6"}, args...)
		}
		return "nmap", args, "", nil
	case "host":
		if !inspectionName.MatchString(r.User) || len(r.User) > 64 {
			return "", nil, "", fmt.Errorf("host 需要有效的 SSH user")
		}
		if r.SSHPort == 0 {
			r.SSHPort = 22
		}
		if r.SSHPort < 1 || r.SSHPort > 65535 {
			return "", nil, "", fmt.Errorf("ssh_port 必须在 1–65535 之间")
		}
		for _, p := range []string{r.IdentityFile, r.KnownHostsFile} {
			if !filepath.IsAbs(p) || strings.ContainsAny(p, "\"\r\n\x00") {
				return "", nil, "", fmt.Errorf("host 需要已有 identity_file 和 known_hosts_file 的安全绝对路径")
			}
			info, err := os.Stat(p)
			if err != nil || !info.Mode().IsRegular() {
				return "", nil, "", fmt.Errorf("SSH 身份文件或已信任主机文件不存在或不是普通文件")
			}
		}
		args := []string{"-F", "none", "-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "IdentitiesOnly=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=10", "-o", "ServerAliveCountMax=1", "-o", `UserKnownHostsFile="` + filepath.ToSlash(r.KnownHostsFile) + `"`, "-i", r.IdentityFile, "-p", strconv.Itoa(r.SSHPort), "--", r.User + "@" + r.Target}
		if r.HostPlatform == "" || r.HostPlatform == "linux" {
			return "ssh", append(args, "sh -s"), linuxInspectionScript, nil
		}
		if r.HostPlatform == "windows" {
			words := utf16.Encode([]rune(windowsInspectionScript))
			encoded := make([]byte, len(words)*2)
			for i, word := range words {
				binary.LittleEndian.PutUint16(encoded[i*2:], word)
			}
			return "ssh", append(args, "powershell -NoProfile -NonInteractive -EncodedCommand "+base64.StdEncoding.EncodeToString(encoded)), "", nil
		}
		return "", nil, "", fmt.Errorf("host_platform 仅支持 linux 或 windows")
	default:
		return "", nil, "", fmt.Errorf("mode 仅支持 services 或 host")
	}
}

func validInspectionHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || !inspectionName.MatchString(label) || strings.HasSuffix(label, "-") || strings.Contains(label, "_") {
			return false
		}
	}
	return true
}

func validInspectionPorts(ports string) bool {
	if ports == "" {
		return false
	}
	for _, part := range strings.Split(ports, ",") {
		bounds := strings.Split(part, "-")
		if len(bounds) > 2 {
			return false
		}
		previous := 0
		for _, bound := range bounds {
			if bound == "" || strings.Trim(bound, "0123456789") != "" {
				return false
			}
			n, err := strconv.Atoi(bound)
			if err != nil || n < 1 || n > 65535 || n < previous {
				return false
			}
			previous = n
		}
	}
	return true
}

type inspectionOutput struct {
	file      *os.File
	remaining int
	truncated bool
}

func (w *inspectionOutput) Write(p []byte) (int, error) {
	size := len(p)
	if len(p) > w.remaining {
		p = p[:w.remaining]
		w.truncated = true
	}
	n, err := w.file.Write(p)
	w.remaining -= n
	if err != nil {
		return n, err
	}
	return size, nil
}

func executeServerInspection(ctx context.Context, req serverInspectionInput, program string, args []string, stdin string, tc *actool.ToolContext, taskID, intentID int64) (map[string]any, error) {
	dir, err := os.MkdirTemp(tc.WorkingDir, "server-check-")
	if err != nil {
		return nil, err
	}
	stdout, err := os.OpenFile(filepath.Join(dir, "stdout.raw"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer stdout.Close()
	stderr, err := os.OpenFile(filepath.Join(dir, "stderr.raw"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer stderr.Close()
	out := &inspectionOutput{file: stdout, remaining: 8 << 20}
	errOut := &inspectionOutput{file: stderr, remaining: 8 << 20}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutSeconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, program, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = tc.WorkingDir, append(os.Environ(), tc.Env...), strings.NewReader(stdin)
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = out, errOut, 2*time.Second
	started := time.Now()
	runErr := cmd.Run()
	if err := stdout.Close(); err != nil {
		return nil, err
	}
	if err := stderr.Close(); err != nil {
		return nil, err
	}
	body := map[string]any{
		"mode": req.Mode, "target": req.Target, "task_id": taskID, "intent_id": intentID,
		"state": "observed", "verification": "unverified", "evidence_dir": filepath.Base(dir),
		"program": program, "arguments": args, "started_at": started.UTC().Format(time.RFC3339Nano),
		"duration_ms": time.Since(started).Milliseconds(), "truncated": out.truncated || errOut.truncated,
		"limitations": []string{"仅记录实际观测，不自动判定漏洞或提升为已复验", "补丁/服务版本需结合适用公告和实际复验，清单不等于安全结论"},
	}
	if cmd.ProcessState != nil {
		body["exit_code"] = cmd.ProcessState.ExitCode()
	}
	if runErr != nil {
		body["state"], body["error"] = "failed", runErr.Error()
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		body["state"] = "timed_out"
	} else if runCtx.Err() != nil {
		body["state"] = "canceled"
	}
	raw, err := os.ReadFile(filepath.Join(dir, "stdout.raw"))
	if err != nil {
		return nil, err
	}
	if body["state"] == "observed" {
		if out.truncated || errOut.truncated {
			body["state"], body["error"] = "incomplete", "输出超过证据上限，已明确标记截断"
		} else if req.Mode == "services" {
			hosts, parseErr := parseInspectionServices(raw)
			if parseErr != nil {
				body["state"], body["error"] = "incomplete", parseErr.Error()
			} else {
				body["hosts"] = hosts
			}
		} else {
			sections := parseInspectionSections(string(raw))
			body["sections"] = sections
			coverage := inspectionCoverage(sections, req.HostPlatform)
			body["coverage"] = coverage
			if len(sections) == 0 {
				body["state"], body["error"] = "incomplete", "主机输出缺少检查分段，不能确认检查执行结果"
			} else if len(coverage["failed"]) > 0 || len(coverage["missing"]) > 0 {
				body["state"], body["error"] = "partial", "部分主机检查失败或未记录，请根据 coverage 逐项核对"
			}
		}
	}
	artifacts := map[string]any{}
	for _, name := range []string{"stdout", "stderr"} {
		path := filepath.Join(dir, name+".raw")
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		hash := sha256.New()
		size, copyErr := io.Copy(hash, f)
		closeErr := f.Close()
		if copyErr != nil || closeErr != nil {
			return nil, errors.Join(copyErr, closeErr)
		}
		artifacts[name] = map[string]any{"path": filepath.ToSlash(filepath.Join(filepath.Base(dir), name+".raw")), "sha256": hex.EncodeToString(hash.Sum(nil)), "bytes": size}
	}
	body["artifacts"] = artifacts
	data, err := json.MarshalIndent(body, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "assessment.json"), data, 0o600); err != nil {
		return nil, err
	}
	return body, nil
}

func parseInspectionServices(raw []byte) ([]map[string]any, error) {
	var scan struct {
		XMLName xml.Name `xml:"nmaprun"`
		Hosts   []struct {
			Status struct {
				State string `xml:"state,attr"`
			} `xml:"status"`
			Addresses []struct {
				Address string `xml:"addr,attr"`
			} `xml:"address"`
			Ports []struct {
				Protocol string `xml:"protocol,attr"`
				Port     int    `xml:"portid,attr"`
				State    struct {
					State string `xml:"state,attr"`
				} `xml:"state"`
				Service struct {
					Name    string `xml:"name,attr"`
					Product string `xml:"product,attr"`
					Version string `xml:"version,attr"`
				} `xml:"service"`
			} `xml:"ports>port"`
		} `xml:"host"`
		Finished struct {
			Exit string `xml:"exit,attr"`
		} `xml:"runstats>finished"`
	}
	if err := xml.Unmarshal(raw, &scan); err != nil {
		return nil, fmt.Errorf("Nmap XML 不完整: %w", err)
	}
	if scan.Finished.Exit != "success" {
		return nil, fmt.Errorf("Nmap 未记录成功结束，不能推断目标安全")
	}
	hosts := make([]map[string]any, 0, len(scan.Hosts))
	for _, host := range scan.Hosts {
		addresses := []string{}
		for _, address := range host.Addresses {
			addresses = append(addresses, address.Address)
		}
		ports := []map[string]any{}
		for _, p := range host.Ports {
			ports = append(ports, map[string]any{"protocol": p.Protocol, "port": p.Port, "state": p.State.State, "service": p.Service.Name, "product": p.Service.Product, "version": p.Service.Version})
		}
		hosts = append(hosts, map[string]any{"state": host.Status.State, "addresses": addresses, "ports": ports})
	}
	return hosts, nil
}

func inspectionCoverage(sections []map[string]any, platform string) map[string][]string {
	expected := []string{"system", "os", "identity", "accounts", "groups", "listeners", "ssh", "packages", "patches"}
	if platform == "windows" {
		expected = []string{"system", "identity", "accounts", "groups", "listeners", "ssh", "patches"}
	}
	coverage := map[string][]string{"observed": {}, "failed": {}, "missing": {}}
	seen := map[string]int{}
	for _, section := range sections {
		seen[section["name"].(string)] = section["exit_code"].(int)
	}
	for _, name := range expected {
		code, ok := seen[name]
		switch {
		case !ok:
			coverage["missing"] = append(coverage["missing"], name)
		case code != 0:
			coverage["failed"] = append(coverage["failed"], name)
		default:
			coverage["observed"] = append(coverage["observed"], name)
		}
	}
	return coverage
}

var inspectionSection = regexp.MustCompile(`^@@ARTEX:([a-z_]+):([0-9]+)@@$`)

func parseInspectionSections(raw string) []map[string]any {
	sections := []map[string]any{}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if match := inspectionSection.FindStringSubmatch(line); match != nil {
			code, _ := strconv.Atoi(match[2])
			sections = append(sections, map[string]any{"name": match[1], "exit_code": code, "output": ""})
		} else if len(sections) > 0 {
			last := sections[len(sections)-1]
			text := last["output"].(string)
			remaining := 16000 - len(text)
			addition := line + "\n"
			if len(addition) > remaining {
				addition = addition[:remaining]
				last["summary_truncated"] = true
			}
			last["output"] = text + addition
		}
	}
	return sections
}

const linuxInspectionScript = `export LC_ALL=C
run_check() {
  section=$1; shift
  result=$("$@" 2>&1); code=$?
  printf '@@ARTEX:%s:%s@@\n%s\n' "$section" "$code" "$result"
}
run_check system uname -a
run_check os cat /etc/os-release
run_check identity id
run_check accounts getent passwd
run_check groups getent group
run_check listeners ss -lntup
run_check ssh sh -c 'if command -v sshd >/dev/null 2>&1; then sshd -T; elif [ -x /usr/sbin/sshd ]; then /usr/sbin/sshd -T; else echo "sshd unavailable"; exit 127; fi'
run_check packages sh -c 'if command -v dpkg-query >/dev/null 2>&1; then dpkg-query -W; elif command -v rpm >/dev/null 2>&1; then rpm -qa; else echo "package inventory unavailable"; exit 127; fi'
run_check patches sh -c 'if command -v apt >/dev/null 2>&1; then echo "Cached metadata only; no repository refresh performed"; apt list --upgradable; else echo "Pending patches require separately supplied trusted advisory data; no network refresh performed"; exit 2; fi'
`

const windowsInspectionScript = `[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
function Invoke-Check($Name, $Action) {
  try { $Result = (& $Action 2>&1 | Out-String); $Code = 0 } catch { $Result = $_.Exception.Message; $Code = 1 }
  Write-Output ("@@ARTEX:{0}:{1}@@" -f $Name, $Code)
  Write-Output $Result
}
$ErrorActionPreference = 'Stop'
Invoke-Check system { Get-CimInstance Win32_OperatingSystem | Select-Object Caption,Version,BuildNumber,OSArchitecture | Format-List }
Invoke-Check identity { whoami /all }
Invoke-Check accounts { Get-LocalUser | Select-Object Name,Enabled,PasswordRequired,PasswordExpires,LastLogon | Format-Table }
Invoke-Check groups { Get-LocalGroup -SID 'S-1-5-32-544' | Get-LocalGroupMember | Select-Object Name,ObjectClass,PrincipalSource | Format-Table }
Invoke-Check listeners { Get-NetTCPConnection -State Listen | Select-Object LocalAddress,LocalPort,OwningProcess | Format-Table }
Invoke-Check patches { Get-HotFix | Select-Object HotFixID,Description,InstalledOn | Format-Table }
Invoke-Check ssh { & "$env:WINDIR\System32\OpenSSH\sshd.exe" -T; if ($LASTEXITCODE -ne 0) { throw "sshd configuration query failed: $LASTEXITCODE" } }
`
