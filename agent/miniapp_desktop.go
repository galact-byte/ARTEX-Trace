package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/Autumn-27/artex/internal/miniappcapture"
	actool "github.com/Autumn-27/norma/tool"
)

func (t *ToolSet) miniappDesktopCapture(ctx context.Context, r miniappAssessmentInput, tc *actool.ToolContext) (actool.Result, error) {
	// Consent comes from the persisted creation-time task, never the model's argument alone.
	if t.ts == nil || t.taskID <= 0 || RunInfoFrom(ctx).TaskID != t.taskID {
		return actool.Errorf("小程序采集需要本任务已保存的明确授权；模型自行声明无效"), nil
	}
	snapshot, err := t.ts.TaskAssessment()
	if err != nil {
		return actool.Errorf(fmt.Sprintf("读取已保存采集授权失败: %v", err)), nil
	}
	if snapshot == nil || snapshot.Plan.Kind != "miniapp" || snapshot.Plan.Options.Mode != "desktop" {
		return actool.Errorf("本任务没有已保存的电脑小程序采集授权"), nil
	}
	expected := snapshot.Plan.Options
	permitted := snapshot.Plan.Target == r.Target && expected.CaptureConsent && r.CaptureConsent && expected.CaptureSeconds == r.CaptureSeconds && slices.Equal(expected.Domains, r.Domains)
	if !permitted || r.ProjectDir != "" || r.PackageFile != "" || r.WSEndpoint != "" || r.AppID != "" || r.Identity != "" || len(r.Steps) > 0 {
		return actool.Errorf("采集参数与本任务已保存的授权不一致；未启动采集或修改分流"), nil
	}
	if err := miniappcapture.ValidateDomains(r.Domains); err != nil {
		return actool.Errorf(err.Error()), nil
	}
	if tc == nil || !filepath.IsAbs(tc.WorkingDir) {
		return actool.Errorf("需要当前任务绝对工作目录"), nil
	}
	exe, err := os.Executable()
	if err != nil {
		return actool.Errorf(err.Error()), nil
	}
	env, err := miniappcapture.LoadEnvironment(filepath.Dir(exe))
	if err != nil {
		return actool.Errorf(err.Error()), nil
	}
	once := filepath.Join(tc.WorkingDir, "miniapp-capture-owner.txt")
	receipt, err := os.OpenFile(once, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return actool.Errorf("本检查已建立采集会话或无法保存独占回执，请复用原证据；不会在恢复任务时重复采集"), nil
	}
	e, err := newClientEvidence(ctx, tc, t.taskID, "wechat-miniapp")
	if err != nil {
		_ = receipt.Close()
		return actool.Errorf(err.Error()), nil
	}
	_, writeErr := receipt.WriteString(filepath.Base(e.dir))
	writeErr = errors.Join(writeErr, receipt.Close())
	if writeErr != nil {
		e.fail(ctx, writeErr)
		return e.finish()
	}
	e.report["mode"] = "desktop"
	e.report["target"] = r.Target
	e.report["domains"] = r.Domains
	e.report["identity_verified"] = false
	e.report["limitations"] = []string{"仅对指定小程序进程名与精确域名TLS443作临时分流，结束后恢复；不新增证书、不改系统代理、不激活窗口。", "未验证小程序/账号身份；同进程名与同域名的其他窗口请求无法据此排除。", "没有执行登录、验证码、提交、接口重放或漏洞复验；抓包、窗口操作及安全结论分别核验。"}
	state, err := miniappcapture.Capture(ctx, exe, miniappcapture.GuardInput{Env: env, Dir: e.dir, Domains: r.Domains, Seconds: r.CaptureSeconds, Consent: true, Parent: os.Getpid()})
	e.report["capture_session"] = state
	if err != nil {
		e.fail(ctx, err)
	}
	file := filepath.Join(e.dir, "http.ndjson")
	if data, readErr := readTaskCapture(context.Background(), file); readErr == nil {
		e.artifacts["http.ndjson"] = map[string]any{"path": filepath.ToSlash(filepath.Join(filepath.Base(e.dir), "http.ndjson")), "bytes": len(data), "sha256": fmt.Sprintf("%x", sha256.Sum256(data))}
		summary, summaryErr := miniappCaptureSummary(data, r.Domains)
		e.report["capture_records"] = summary
		e.report["summarized_record_count"] = len(summary)
		e.report["capture_summary_limit"] = 100
		e.report["capture_file"] = filepath.ToSlash(filepath.Join(filepath.Base(e.dir), "http.ndjson"))
		e.report["next_step"] = "使用import_client_capture导入capture_file，再按明确目标关联流量；不要扩展采集或重放范围。"
		if summaryErr != nil {
			e.fail(ctx, summaryErr)
		} else if len(summary) == 0 {
			e.fail(ctx, errors.New("采集窗口内没有获得授权域名的请求；不能当作检查通过"))
		}
	} else if err == nil {
		e.fail(ctx, readErr)
	}
	for _, name := range []string{"capture-error.txt", "capture-truncated.txt"} {
		if _, err := os.Stat(filepath.Join(e.dir, name)); err == nil {
			e.fail(ctx, errors.New("采集器报告证据不完整: "+name))
		}
	}
	return e.finish()
}
func miniappCaptureSummary(data []byte, domains []string) ([]map[string]any, error) {
	summary := []map[string]any{}
	scan := bufio.NewScanner(bytes.NewReader(data))
	scan.Buffer(make([]byte, 4096), 8*1024*1024)
	for scan.Scan() {
		var event struct {
			Host     string `json:"host"`
			Port     int    `json:"port"`
			TLS      bool   `json:"tls"`
			Request  []byte `json:"request"`
			Response []byte `json:"response"`
		}
		if json.Unmarshal(scan.Bytes(), &event) != nil || !slices.Contains(domains, event.Host) || !event.TLS || event.Port != 443 {
			return summary, errors.New("采集记录包含无效或越界来源")
		}
		req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(event.Request)))
		if err != nil {
			return summary, fmt.Errorf("采集请求不能解析: %w", err)
		}
		_ = req.Body.Close()
		if len(summary) < 100 {
			path := req.URL.Path
			if len(path) > 2048 {
				path = path[:2048] + "..."
			}
			summary = append(summary, map[string]any{"host": event.Host, "method": req.Method, "path": path, "response_observed": len(event.Response) > 0})
		}
	}
	return summary, scan.Err()
}
