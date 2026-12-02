package server

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Autumn-27/artex/internal/androidruntime"
	"github.com/Autumn-27/artex/internal/assessment"
	"github.com/Autumn-27/artex/internal/miniappcapture"
)

type assessmentArtifact struct {
	Path       string   `json:"path"`
	Format     string   `json:"format"`
	Bytes      int64    `json:"bytes,omitempty"`
	EntryCount int      `json:"entry_count,omitempty"`
	Manifest   string   `json:"manifest,omitempty"`
	AppID      string   `json:"app_id,omitempty"`
	Pages      []string `json:"pages,omitempty"`
}

// Read local metadata only. Do not invoke native assessment tools or create evidence
// before the task and its intent exist. Files are rechecked during task creation.
func inspectAssessmentArtifact(in assessment.Input) (*assessmentArtifact, error) {
	if !filepath.IsAbs(in.Target) {
		return nil, fmt.Errorf("请选择上传文件，或填写服务端本机的绝对路径")
	}
	st, err := os.Stat(in.Target)
	if err != nil {
		return nil, fmt.Errorf("无法读取目标：%w", err)
	}
	a := &assessmentArtifact{Path: in.Target, Bytes: st.Size()}
	if in.Kind == "miniapp" && st.IsDir() {
		config, err := assessmentProjectJSON(in.Target, "project.config.json")
		if err != nil {
			return nil, err
		}
		id, _ := config["appid"].(string)
		if !regexp.MustCompile(`^wx[0-9a-fA-F]{16}$`).MatchString(id) {
			return nil, fmt.Errorf("工程 project.config.json 未提供有效微信 appid")
		}
		sub, _ := config["miniprogramRoot"].(string)
		if filepath.IsAbs(sub) || strings.Contains(sub, "\\") {
			return nil, fmt.Errorf("miniprogramRoot 不能指向工程外部")
		}
		app, err := assessmentProjectJSON(in.Target, filepath.Join(sub, "app.json"))
		if err != nil {
			return nil, err
		}
		a.Format = "wechat-project"
		a.AppID = id
		a.Bytes = 0
		if pages, ok := app["pages"].([]any); ok {
			for _, v := range pages {
				if p, ok := v.(string); ok {
					a.Pages = append(a.Pages, p)
				}
			}
		}
		if len(a.Pages) > 500 {
			a.Pages = a.Pages[:500]
		}
		return a, nil
	}
	if !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > 512<<20 {
		return nil, fmt.Errorf("安装包须为非空普通文件，且不超过 512 MiB")
	}
	f, err := os.Open(in.Target)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if in.Kind == "miniapp" {
		if !strings.EqualFold(filepath.Ext(in.Target), ".wxapkg") {
			return nil, fmt.Errorf("请选择微信工程目录或未加密 wxapkg")
		}
		h := make([]byte, 14)
		if _, err := io.ReadFull(f, h); err != nil {
			return nil, fmt.Errorf("wxapkg 头不完整")
		}
		if h[0] != 0xbe || h[13] != 0xed {
			return nil, fmt.Errorf("只支持未加密 BE/ED 头 wxapkg；不自动解密")
		}
		index, body := int64(binary.BigEndian.Uint32(h[5:9])), int64(binary.BigEndian.Uint32(h[9:13]))
		if index < 4 || index > 8<<20 || index+body+14 != st.Size() {
			return nil, fmt.Errorf("wxapkg 索引或包长度无效")
		}
		a.Format = "wxapkg-header-only"
		return a, nil
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return nil, fmt.Errorf("安装包不是可读 ZIP：%w", err)
	}
	if len(z.File) > 100000 {
		return nil, fmt.Errorf("安装包文件条目超过上限")
	}
	for _, entry := range z.File {
		name := entry.Name
		match := in.Kind == "android" && name == "AndroidManifest.xml"
		if in.Kind == "ios" {
			parts := strings.Split(name, "/")
			match = len(parts) == 3 && parts[0] == "Payload" && strings.HasSuffix(parts[1], ".app") && parts[2] == "Info.plist"
		}
		if !match {
			continue
		}
		if a.Manifest != "" {
			return nil, fmt.Errorf("安装包存在重复或多个主配置，无法唯一识别")
		}
		if entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > 4<<20 {
			return nil, fmt.Errorf("主配置为空或超过 4 MiB")
		}
		r, err := entry.Open()
		if err != nil {
			return nil, err
		}
		_, readErr := io.Copy(io.Discard, io.LimitReader(r, 4<<20+1))
		closeErr := r.Close()
		if readErr != nil {
			return nil, fmt.Errorf("主配置损坏：%w", readErr)
		}
		if closeErr != nil {
			return nil, closeErr
		}
		a.Manifest = name
	}
	if a.Manifest == "" {
		return nil, fmt.Errorf("安装包内缺少 AndroidManifest.xml 或 Payload/*.app/Info.plist")
	}
	a.Format = "archive-manifest-only"
	a.EntryCount = len(z.File)
	return a, nil
}

func assessmentProjectJSON(root, relative string) (map[string]any, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	p, err := filepath.EvalSymlinks(filepath.Join(realRoot, relative))
	if err != nil {
		return nil, fmt.Errorf("工程配置不可读：%w", err)
	}
	rel, err := filepath.Rel(realRoot, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("工程配置指向工程外部")
	}
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, fmt.Errorf("工程配置必须为不超过 1 MiB 的普通文件")
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil || result == nil {
		return nil, fmt.Errorf("工程配置不是有效 JSON 对象：%s", relative)
	}
	return result, nil
}

func (s *Server) prepareAssessmentInputs(result *assessmentPreparation, input assessment.Input, add func(string, bool, string)) error {
	if input.Kind == "miniapp" && input.Options.Mode == "desktop" {
		exe, err := os.Executable()
		if err == nil {
			_, err = miniappcapture.LoadEnvironment(filepath.Dir(exe))
		}
		if err != nil {
			add("本机小程序采集环境", false, err.Error())
		} else {
			add("本机小程序采集环境", true, "已只读核对现有Java、Burp、Mihomo配置与本机控制管道；尚未启动采集、连接小程序或验证既有证书")
		}
		return nil
	}
	if input.Kind == "android" || input.Kind == "ios" || input.Kind == "miniapp" {
		a, err := inspectAssessmentArtifact(input)
		if err != nil {
			add("本机输入文件", false, err.Error())
		} else {
			result.Artifact = a
			add("本机输入文件", true, "已只读检查安装包主配置或微信工程；这不是完整静态审计或动态证据")
			if input.Kind == "miniapp" && input.Options.Mode == "workflow" && a.AppID != "" && a.AppID != input.Options.AppID {
				add("工程与开发者工具 appId", false, "输入 appId 与工程实际 appid 不一致")
			}
		}
	}
	var programs []string
	switch input.Kind {
	case "android":
		programs = append(programs, "aapt2")
		if input.Options.Mode == "workflow" || input.Options.Mode == "emulator" {
			programs = append(programs, "adb")
		}
	case "ios":
		programs = append(programs, "python|python3")
	case "server":
		programs = append(programs, "nmap")
	case "miniapp":
		if input.Options.Mode == "workflow" {
			programs = append(programs, "node")
		}
	}
	for _, program := range programs {
		path := ""
		for _, name := range strings.Split(program, "|") {
			if p, err := androidruntime.LookPath(name); err == nil {
				path = p
				break
			}
		}
		detail := "未找到现有 " + program + "，不会自动安装；请配置已有运行环境"
		if path != "" {
			detail = "找到现有程序 " + path + "；尚未验证版本、设备、会话或实际调用"
		}
		add(program+" 可执行文件", path != "", detail)
	}
	if input.Kind == "miniapp" && input.Options.Mode == "workflow" {
		module := os.Getenv("ARTEX_MINIPROGRAM_AUTOMATOR_MODULE")
		if module == "" {
			module = "miniprogram-automator"
		}
		ready := false
		detail := "无法解析已有 miniprogram-automator；请配置现有 Node 模块，或用 ARTEX_MINIPROGRAM_AUTOMATOR_MODULE 指向已有安装，不会自动下载"
		if node, err := exec.LookPath("node"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			// Match the worker's node -e resolution without loading module code or connecting to a session.
			err = exec.CommandContext(ctx, node, "-e", `try { require.resolve(process.argv[1]); } catch (_) { process.exit(1); }`, module).Run()
			ready = err == nil
			if ctx.Err() != nil {
				detail = "miniprogram-automator 模块解析超时；尚不能确认依赖可用"
			}
			cancel()
		}
		if ready {
			detail = "已解析已有模块入口；未加载模块、核验 SDK 接口或连接开发者工具，会话与实际调用仍需执行时核实"
		}
		add("miniprogram-automator 模块", ready, detail)
	}
	if input.Kind == "web" && input.Options.Mode == "workflow" {
		worker, err := s.m.pg.GetAgentByKey("worker")
		if err != nil {
			return err
		}
		workflows := map[string]bool{}
		if worker != nil {
			ids, err := s.m.pg.AgentVisible(worker.ID, "mcp")
			if err != nil {
				return err
			}
			visible := map[int64]bool{}
			for _, id := range ids {
				visible[id] = true
			}
			servers, err := s.m.pg.ListMCP()
			if err != nil {
				return err
			}
			for _, server := range servers {
				if !server.Enabled || !visible[server.ID] {
					continue
				}
				for _, tool := range server.Tools {
					for _, suffix := range []string{"__browser_run_code", "__browser_run_code_unsafe", "__inspect_web_flow"} {
						if strings.HasPrefix(tool, "mcp__") && strings.HasSuffix(tool, suffix) {
							workflows[strings.TrimSuffix(tool, suffix)+"__inspect_web_flow"] = true
						}
					}
				}
			}
		}
		detail := "需要 worker 直接可见、已启用且已发现 browser_run_code 的浏览器 MCP；多个浏览器同时可见时请仅保留本任务要用的一项，避免选错会话"
		if len(workflows) == 1 {
			for name := range workflows {
				detail = "将复用 " + name + "；这里只核对配置，不连接远程浏览器或验证登录态"
			}
		}
		add("浏览器工作流", len(workflows) == 1, detail)
	}
	return nil
}
