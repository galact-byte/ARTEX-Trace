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
	"os/exec"
	"path/filepath"
	"time"

	actool "github.com/Autumn-27/norma/tool"
)

// clientEvidence owns only artifacts from this invocation, never the input package or device data.
type clientEvidence struct {
	dir       string
	report    map[string]any
	artifacts map[string]any
	remaining int
}

func newClientEvidence(ctx context.Context, tc *actool.ToolContext, taskID int64, platform string) (*clientEvidence, error) {
	info := RunInfoFrom(ctx)
	if taskID == 0 {
		taskID = info.TaskID
	}
	if taskID <= 0 || (info.TaskID > 0 && info.TaskID != taskID) || tc == nil || !filepath.IsAbs(tc.WorkingDir) {
		return nil, errors.New("需要相符的任务上下文和绝对工作目录保留原始证据")
	}
	dir, err := os.MkdirTemp(tc.WorkingDir, platform+"-assessment-")
	if err != nil {
		return nil, err
	}
	artifacts := map[string]any{}
	return &clientEvidence{dir: dir, remaining: 32 * 1024 * 1024, artifacts: artifacts, report: map[string]any{
		"platform": platform, "task_id": taskID, "intent_id": info.IntentID, "observed_at": time.Now().UTC().Format(time.RFC3339Nano),
		"state": "observed", "verification": "unverified", "capture_complete": false, "evidence_dir": filepath.Base(dir), "artifacts": artifacts,
		"limitations": []string{"执行记录不是漏洞复验结论；未执行的检查不视为通过。", "未自动更改系统代理、证书、设备授权或登录状态；未采集到的客户端网络请求不视为已覆盖。"},
	}}, nil
}

func (e *clientEvidence) save(name string, data []byte) error {
	if len(data) > e.remaining {
		return errors.New("本次证据超过 32 MiB 上限，不能记录为完整")
	}
	path := filepath.Join(e.dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	e.artifacts[name] = map[string]any{"path": filepath.ToSlash(filepath.Join(filepath.Base(e.dir), name)), "sha256": hex.EncodeToString(sum[:]), "bytes": len(data)}
	e.remaining -= len(data)
	return nil
}

func (e *clientEvidence) finish() (actool.Result, error) {
	e.report["completed_at"] = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := json.MarshalIndent(e.report, "", "  ")
	if err != nil {
		return actool.Result{}, err
	}
	if err := os.WriteFile(filepath.Join(e.dir, "assessment.json"), data, 0600); err != nil {
		return actool.Result{}, err
	}
	result, err := jsonResult(e.report)
	result.IsError = e.report["state"] != "observed"
	return result, err
}

func (e *clientEvidence) fail(ctx context.Context, err error) {
	e.report["state"] = "partial"
	e.report["error"] = err.Error()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		e.report["state"] = "timed_out"
	} else if ctx.Err() != nil {
		e.report["state"] = "cancelled"
	}
}

type clientOutput struct {
	bytes.Buffer
	max       int
	truncated bool
}

func (w *clientOutput) Write(p []byte) (int, error) {
	n := len(p)
	left := w.max - w.Len()
	if len(p) > left {
		p = p[:left]
		w.truncated = true
	}
	_, err := w.Buffer.Write(p)
	return n, err
}

func (e *clientEvidence) command(ctx context.Context, executable, stem string, args ...string) ([]byte, error) {
	limit := min(8*1024*1024, e.remaining/2)
	out := &clientOutput{max: limit}
	errout := &clientOutput{max: limit}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Stdout = out
	cmd.Stderr = errout
	cmd.WaitDelay = 2 * time.Second
	runErr := cmd.Run()
	for _, part := range []struct {
		name string
		data []byte
	}{{stem + ".stdout", out.Bytes()}, {stem + ".stderr", errout.Bytes()}} {
		if err := e.save(part.name, part.data); err != nil {
			return out.Bytes(), errors.Join(runErr, err)
		}
	}
	if out.truncated || errout.truncated {
		e.report["output_truncated"] = true
		runErr = errors.Join(runErr, errors.New("命令输出超过本次证据上限，已保留前缀，检查不完整"))
	}
	return out.Bytes(), runErr
}

func hashClientFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if !st.Mode().IsRegular() {
		return "", 0, fmt.Errorf("输入不是普通文件")
	}
	hash := sha256.New()
	n, err := io.Copy(hash, f)
	return hex.EncodeToString(hash.Sum(nil)), n, err
}
