package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

type clientTrafficInput struct {
	CaptureSourceSHA256 string   `json:"capture_source_sha256"`
	AssessmentFile      string   `json:"assessment_file"`
	TargetOrigin        string   `json:"target_origin"`
	TrafficIDs          []string `json:"traffic_ids"`
}

type clientTrafficSource struct {
	Platform    string    `json:"platform"`
	TaskID      int64     `json:"task_id"`
	Mode        string    `json:"mode"`
	State       string    `json:"state"`
	ObservedAt  time.Time `json:"observed_at"`
	CompletedAt time.Time `json:"completed_at"`
	Identity    string    `json:"identity"`
	Serial      string    `json:"serial"`
	DeviceID    string    `json:"device_id"`
	SessionID   string    `json:"session_id"`
	PackageID   string    `json:"package_id"`
	BundleID    string    `json:"bundle_id"`
	AppID       string    `json:"app_id"`
}

// ClientTrafficEvidenceTool copies existing exchanges; it never routes or replays traffic.
func ClientTrafficEvidenceTool(store *traffic.Traffic) actool.CoreTool {
	return actool.Build(actool.Spec{Name: "associate_client_traffic", Description: "将已有流量复制为当前任务的候选证据。客户端运行流程提供 assessment_file；外部离线导入则提供 capture_source_sha256，二者只能选一项。两种方式均需明确授权 target_origin 和 1–20 个 traffic_ids，逐条核对来源和目标、保留原始字节与 SHA-256。外部导入不冒充客户端 workflow；不证明设备/账号身份，不标记完整采集或漏洞已复验，不配置代理/证书、不重放请求。仅在流量存储开启时可用。", Schema: obj(map[string]any{
		"capture_source_sha256": str("已导入的外部抓包源文件 SHA-256，与 assessment_file 二选一"),
		"assessment_file":       str("当前任务工作目录内 workflow 的 assessment.json 相对路径"),
		"target_origin":         str("明确授权的 HTTP(S) 源，仅 scheme://host[:port]，不含路径/凭证/查询"),
		"traffic_ids":           map[string]any{"type": "array", "minItems": 1, "maxItems": 20, "items": str("已有流量 ID"), "uniqueItems": true},
	}, "target_origin", "traffic_ids"), Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
		var r clientTrafficInput
		if len(raw) > 16384 {
			return actool.Errorf("关联参数过大"), nil
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		source, data, origin, err := r.load(ctx, tc, store)
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		e, err := newClientEvidence(ctx, tc, source.TaskID, "client-traffic")
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		e.report["mode"] = "association"
		e.report["association_verified"] = false
		e.report["identity_verified"] = false
		e.report["source_platform"] = source.Platform
		e.report["source_state"] = source.State
		sourceArtifact := "source-assessment.json"
		if r.CaptureSourceSHA256 != "" {
			sourceArtifact = "source-capture.json"
			e.report["source_sha256"] = r.CaptureSourceSHA256
			e.report["limitations"] = append(e.report["limitations"].([]string), "外部导入仅证明已有报文与来源文件的关联；时间戳来自源文件，不证明独立采集时间、客户端执行流程或漏洞成立。")
		} else {
			e.report["source_assessment"] = r.AssessmentFile
		}
		e.report["source_observed_at"] = source.ObservedAt
		e.report["source_completed_at"] = source.CompletedAt
		e.report["identity"] = source.Identity
		e.report["serial"] = source.Serial
		e.report["device_id"] = source.DeviceID
		e.report["session_id"] = source.SessionID
		e.report["package_id"] = source.PackageID
		e.report["bundle_id"] = source.BundleID
		e.report["app_id"] = source.AppID
		e.report["target_origin"] = origin
		e.report["limitations"] = append(e.report["limitations"].([]string), "仅校验目标源和时间窗口；录制时间精度为秒，同秒记录仍可能来自其他设备或账号。操作者身份标签不是服务端身份凭证。", "候选关联不证明捕获了全部客户端请求，也不证明 TLS、证书固定或原生网络栈已覆盖。")
		flows := []map[string]any{}
		e.report["flows"] = flows
		err = e.save(sourceArtifact, data)
		if err == nil {
			err = store.ReadEvidence(ctx, r.TrafficIDs, func(flow traffic.EvidenceExchange) error {
				parsed, parseErr := url.Parse(flow.URL)
				if parseErr != nil || parsed.User != nil || clientTrafficOrigin(parsed) != origin {
					return fmt.Errorf("流量 %s 不属于指定目标源", flow.ID)
				}
				if flow.TS < source.ObservedAt.Unix() || flow.TS > source.CompletedAt.Unix() {
					return fmt.Errorf("流量 %s 不在客户端执行时间窗口内", flow.ID)
				}
				stem := fmt.Sprintf("flow-%02d", len(flows)+1)
				if err := e.save(stem+".request-head.txt", []byte(flow.ReqHead)); err != nil {
					return err
				}
				if err := e.save(stem+".response-head.txt", []byte(flow.RespHead)); err != nil {
					return err
				}
				for _, part := range []struct {
					name   string
					reader io.Reader
					length int64
					hash   string
				}{{"request", flow.Request, flow.ReqLen, flow.ReqHash}, {"response", flow.Response, flow.RespLen, flow.RespHash}} {
					if err := ctx.Err(); err != nil {
						return err
					}
					limit := min(8*1024*1024, e.remaining)
					body, err := io.ReadAll(io.LimitReader(part.reader, int64(limit)+1))
					if err != nil {
						return err
					}
					if len(body) > limit {
						return errors.New("流量报文超过本次证据上限，关联不完整")
					}
					if int64(len(body)) != part.length {
						return fmt.Errorf("流量 %s 的 %s 正文长度与录制索引不符，证据不完整", flow.ID, part.name)
					}
					if part.hash != "" && fmt.Sprintf("%x", sha256.Sum256(body)) != part.hash {
						return fmt.Errorf("流量 %s 的 %s 正文 SHA-256 与录制存储不符，证据已损坏", flow.ID, part.name)
					}
					if err := e.save(stem+"."+part.name+"-body.bin", body); err != nil {
						return err
					}
				}
				flows = append(flows, map[string]any{"traffic_id": flow.ID, "url": flow.URL, "method": flow.Method, "status": flow.Status, "timestamp": flow.TS, "artifact_stem": stem, "association_verified": false})
				e.report["flows"] = flows
				return nil
			})
		}
		if err == nil && r.CaptureSourceSHA256 != "" {
			var summary strings.Builder
			fmt.Fprintf(&summary, "# 外部抓包观察证据\n\n任务：%d\n\n目标源：`%s`\n\n来源 SHA-256：`%s`\n\n已复制 %d 组请求与响应。仅为观察记录，非漏洞；未验证客户端、账号身份或完整采集，未执行请求重放。\n\n", source.TaskID, origin, r.CaptureSourceSHA256, len(flows))
			for _, flow := range flows {
				fmt.Fprintf(&summary, "- 流量 `%s`：%s，HTTP %v；原始正文见 `%s.*-body.bin`。\n", flow["traffic_id"], flow["method"], flow["status"], flow["artifact_stem"])
			}
			err = e.save("summary.md", []byte(summary.String()))
		}
		if err != nil {
			e.fail(ctx, err)
		}
		return e.finish()
	}})
}

func (r clientTrafficInput) load(ctx context.Context, tc *actool.ToolContext, store *traffic.Traffic) (clientTrafficSource, []byte, string, error) {
	var source clientTrafficSource
	fail := func(err error) (clientTrafficSource, []byte, string, error) { return source, nil, "", err }
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if tc == nil || !filepath.IsAbs(tc.WorkingDir) || RunInfoFrom(ctx).TaskID <= 0 {
		return fail(errors.New("关联需要当前任务上下文和绝对工作目录"))
	}
	u, err := url.Parse(r.TargetOrigin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || len(r.TargetOrigin) > 2048 {
		return fail(errors.New("target_origin 必须是无凭证/路径/查询的 HTTP(S) 源"))
	}
	if len(r.TrafficIDs) < 1 || len(r.TrafficIDs) > 20 {
		return fail(errors.New("需要 1–20 个明确流量 ID"))
	}
	seen := map[string]bool{}
	for _, id := range r.TrafficIDs {
		if strings.TrimSpace(id) == "" || len(id) > 128 || seen[id] {
			return fail(errors.New("流量 ID 为空、过长或重复"))
		}
		seen[id] = true
	}
	if r.CaptureSourceSHA256 != "" {
		return r.loadImportedCapture(ctx, store, clientTrafficOrigin(u))
	}
	if filepath.Base(r.AssessmentFile) != "assessment.json" {
		return fail(errors.New("需要已有 workflow 的 assessment.json"))
	}
	path, err := clientProjectFile(tc.WorkingDir, r.AssessmentFile)
	if err != nil {
		return fail(err)
	}
	file, err := os.Open(path)
	if err != nil {
		return fail(err)
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return fail(err)
	}
	if !st.Mode().IsRegular() || st.Size() > 1024*1024 {
		return fail(errors.New("客户端证据不是受限大小的普通文件"))
	}
	data, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
	if err != nil {
		return fail(err)
	}
	if len(data) > 1024*1024 {
		return fail(errors.New("客户端证据过大"))
	}
	if err := json.Unmarshal(data, &source); err != nil {
		return fail(err)
	}
	if source.TaskID != RunInfoFrom(ctx).TaskID {
		return fail(errors.New("客户端证据不属于当前任务"))
	}
	if source.Mode != "workflow" || (source.Platform != "android" && source.Platform != "ios" && source.Platform != "wechat-miniapp") {
		return fail(errors.New("仅可关联客户端运行流程证据，不可关联静态包或关联报告"))
	}
	switch source.State {
	case "observed", "partial", "timed_out", "cancelled":
	default:
		return fail(errors.New("客户端流程未运行，不能关联流量"))
	}
	if source.ObservedAt.IsZero() || source.CompletedAt.IsZero() || source.CompletedAt.Before(source.ObservedAt) || source.CompletedAt.Sub(source.ObservedAt) > time.Hour {
		return fail(errors.New("客户端执行时间窗口缺失或无效"))
	}
	return source, data, clientTrafficOrigin(u), nil
}

func clientTrafficOrigin(u *url.URL) string {
	port := u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return strings.ToLower(u.Scheme) + "://" + host
}
