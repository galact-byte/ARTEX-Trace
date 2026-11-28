package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

// ClientCaptureImportTool reads only an existing file inside the current task workspace.
func ClientCaptureImportTool(store *traffic.Traffic) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "import_client_capture",
		Description: "将当前任务工作目录内已有的 scoped capture NDJSON 导入流量库，返回来源 SHA-256、完整/排除/重复计数及 traffic_ids，并保存任务导入回执。随后用 associate_client_traffic 按明确授权目标关联证据。仅离线读取，不采集、不重放、不调用模型，不修改源文件、代理或证书；来源不证明账号身份、完整采集或漏洞成立。最多32 MiB，仅流量存储开启时可用。",
		Schema: obj(map[string]any{
			"capture_file":    str("当前任务工作目录内已有抓包文件的相对路径"),
			"expected_sha256": str("可选的预期来源 SHA-256；不匹配时拒绝导入且不写流量"),
		}, "capture_file"),
		Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			var input struct {
				File     string `json:"capture_file"`
				Expected string `json:"expected_sha256"`
			}
			if len(raw) > 16384 {
				return actool.Errorf("导入参数过大"), nil
			}
			if err := json.Unmarshal(raw, &input); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			taskID := RunInfoFrom(ctx).TaskID
			if store == nil || tc == nil || !filepath.IsAbs(tc.WorkingDir) || taskID <= 0 {
				return actool.Errorf("导入需要已开启的流量存储、当前任务上下文和绝对工作目录"), nil
			}
			if err := ctx.Err(); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if input.File == "" || len(input.File) > 2048 {
				return actool.Errorf("需要任务目录内受限长度的 capture_file"), nil
			}
			if input.Expected != "" {
				expected, err := hex.DecodeString(input.Expected)
				if err != nil || len(expected) != sha256.Size {
					return actool.Errorf("expected_sha256 必须为 SHA-256"), nil
				}
			}
			file, err := clientProjectFile(tc.WorkingDir, input.File)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			data, err := readTaskCapture(ctx, file)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			hash := fmt.Sprintf("%x", sha256.Sum256(data))
			if input.Expected != "" && strings.ToLower(input.Expected) != hash {
				return actool.Errorf("抓包来源 SHA-256 与预期不符，未导入"), nil
			}
			e, err := newClientEvidence(ctx, tc, taskID, "capture-import")
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			e.report["mode"] = "offline-import"
			e.report["identity_verified"] = false
			e.report["source_sha256"] = hash
			e.report["capture_file"] = input.File
			e.report["limitations"] = append(e.report["limitations"].([]string), "导入回执仅证明已有文件的来源与流量存储关联；不证明客户端身份、完整采集或漏洞成立。")
			// Import the exact bytes that were hashed, even if the source changes later.
			imported, err := store.ImportCapture(ctx, bytes.NewReader(data))
			if err == nil {
				e.report["import"] = imported
				receipt, marshalErr := json.MarshalIndent(imported, "", "  ")
				err = marshalErr
				if err == nil {
					err = e.save("import-receipt.json", receipt)
				}
			}
			if err != nil {
				e.fail(ctx, err)
			}
			return e.finish()
		},
	})
}

func readTaskCapture(ctx context.Context, path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("抓包输入不是普通文件")
	}
	if info.Size() > traffic.MaxCaptureImportBytes {
		return nil, traffic.ErrCaptureTooLarge
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, traffic.MaxCaptureImportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > traffic.MaxCaptureImportBytes {
		return nil, traffic.ErrCaptureTooLarge
	}
	return data, ctx.Err()
}
