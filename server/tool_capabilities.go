package server

import (
	"bytes"
	"context"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/traffic"
)

// Runtime checks prove only that a known executable answers its version command.
// They never execute catalog commands, scripts, remote URLs, or target scans.
type toolRuntime struct {
	Name      string `json:"name,omitempty"`
	Origin    string `json:"origin"`
	Status    string `json:"status"`
	Reason    string `json:"reason"`
	Path      string `json:"path,omitempty"`
	Output    string `json:"output,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
	Scope     string `json:"scope,omitempty"`
}

type toolCapabilityDTO struct {
	*db.Tool
	Runtime toolRuntime `json:"runtime"`
}

type runtimeSpec struct {
	name       string
	candidates []string
	args       []string
	version    string
}

var runtimeSpecs = []runtimeSpec{
	{"python", []string{"python3", "python"}, []string{"--version"}, `(?m)^Python 3\.`},
	{"node", []string{"node"}, []string{"--version"}, `(?m)^v[0-9]+\.`},
	{"java", []string{"java"}, []string{"-version"}, `(?m)^(openjdk|java) version "`},
	{"nmap", []string{"nmap"}, []string{"-V"}, `(?m)^Nmap version `},
	{"adb", []string{"adb"}, []string{"version"}, `(?m)^Android Debug Bridge version `},
}

func catalogCapabilities(tools []*db.Tool) []toolCapabilityDTO {
	native := make(map[string]bool)
	for _, seed := range agent.BuiltinToolSeeds() {
		native[seed.Key] = true
	}
	for _, key := range platformToolKeys {
		native[key] = true
	}
	for _, meta := range append(traffic.SeedToolMetas(), agent.ClientTrafficEvidenceTool(nil), agent.ClientCaptureImportTool(nil)) {
		native[meta.Name()] = true
	}
	result := make([]toolCapabilityDTO, 0, len(tools))
	for _, tool := range tools {
		r := toolRuntime{Origin: "external", Status: "unverified", Reason: "已配置，未验证实际执行；运行环境检测不等于此工具测试通过"}
		switch {
		case tool.Kind == "http":
			r.Origin = "remote"
			r.Reason = "远程请求配置，尚未验证服务连接与授权；列表读取不会发送请求"
		case native[tool.Key] && tool.System:
			r.Origin, r.Status = "native", "provided"
			r.Reason = "程序提供原生处理器；是否可调用仍取决于任务绑定与运行条件"
		}
		if !tool.Enabled {
			r.Status, r.Reason = "disabled", "已停用，不会因运行环境检测而启用"
		}
		result = append(result, toolCapabilityDTO{Tool: tool, Runtime: r})
	}
	return result
}

func runtimeDeclarations() []toolRuntime {
	result := make([]toolRuntime, 0, len(runtimeSpecs))
	for _, spec := range runtimeSpecs {
		result = append(result, toolRuntime{Name: spec.name, Origin: "external", Status: "unverified", Reason: "尚未检测本机可执行程序", Scope: "executable_version_only"})
	}
	return result
}

func (s *Server) pgCheckRuntime(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Runtime string `json:"runtime"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, spec := range runtimeSpecs {
		if spec.name != req.Runtime {
			continue
		}
		if spec.name == "python" {
			configured, ok, err := s.m.pg.GetSetting(settingPythonInterp)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, "无法读取解释器配置")
				return
			}
			if ok && strings.TrimSpace(configured) != "" {
				spec.candidates = []string{strings.TrimSpace(configured)}
			}
		}
		writeJSON(w, http.StatusOK, probeRuntime(r.Context(), spec))
		return
	}
	writeErr(w, http.StatusBadRequest, "仅允许检测内置清单中的运行环境")
}

// Keep draining output after the evidence limit, without retaining unlimited data.
type runtimeOutput struct{ bytes.Buffer }

func (b *runtimeOutput) Write(p []byte) (int, error) {
	n := len(p)
	if left := 8192 - b.Len(); left > 0 {
		_, _ = b.Buffer.Write(p[:min(len(p), left)])
	}
	return n, nil
}

func probeRuntime(parent context.Context, spec runtimeSpec) toolRuntime {
	r := toolRuntime{Name: spec.name, Origin: "external", Status: "missing", Reason: "未找到可执行程序", Scope: "executable_version_only", CheckedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	for _, candidate := range spec.candidates {
		if ctx.Err() != nil {
			break
		}
		path, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		r.Path = path
		command := exec.CommandContext(ctx, path, spec.args...)
		command.WaitDelay = 200 * time.Millisecond
		var output runtimeOutput
		command.Stdout, command.Stderr = &output, &output
		err = command.Run()
		r.Output = strings.TrimSpace(output.String())
		switch {
		case ctx.Err() != nil:
			break
		case err != nil:
			r.Status, r.Reason = "unusable", "程序存在，但版本命令执行失败："+err.Error()
		case !regexp.MustCompile(spec.version).MatchString(r.Output):
			r.Status, r.Reason = "unusable", "程序返回成功，但未识别到预期版本信息"
		default:
			r.Status, r.Reason = "verified", "版本命令已通过；不代表扫描权限、设备、远程连接或具体工具已验证"
			return r
		}
	}
	if ctx.Err() != nil {
		r.Status, r.Reason = "timeout", "运行环境检测超时"
		if parent.Err() != nil {
			r.Status, r.Reason = "cancelled", "运行环境检测已取消"
		}
	}
	return r
}
