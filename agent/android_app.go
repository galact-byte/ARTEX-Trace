package agent

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/Autumn-27/artex/internal/androidruntime"
)

var androidBadgingActivity = regexp.MustCompile(`(?m)^launchable-activity: name='([^']+)'`)

func (r androidAssessmentInput) prepareApp(ctx context.Context, e *clientEvidence) error {
	adb, err := androidruntime.LookPath("adb")
	if err != nil {
		return errors.New("未找到已有 adb，无法连接测试模拟器")
	}
	aapt, err := androidruntime.LookPath("aapt2")
	if err != nil {
		return errors.New("未找到已有 aapt2，无法识别 APK")
	}
	raw, err := e.command(ctx, adb, "app-devices", "devices", "-l")
	if err != nil {
		return err
	}
	online, seen := androidOnlineDevices(raw)
	if !seen {
		raw, err = connectRunningMuMu(ctx, e, adb, r.Serial)
		if err != nil {
			return err
		}
		online, _ = androidOnlineDevices(raw)
	}
	if r.Serial == "" {
		if len(online) != 1 {
			return fmt.Errorf("找到 %d 台在线设备；请打开并授权一台测试模拟器，多台时明确选择设备", len(online))
		}
		r.Serial = online[0]
	} else {
		found := false
		for _, serial := range online {
			found = found || serial == r.Serial
		}
		if !found {
			return errors.New("所选测试设备不在线或未授权；不会改选其他设备")
		}
	}
	e.report["serial"] = r.Serial
	if err := r.inspectPackage(ctx, e, aapt); err != nil {
		return err
	}
	metadata := e.report["package"].(map[string]any)
	r.PackageID, _ = metadata["package_id"].(string)
	activity, _ := metadata["launchable_activity"].(string)
	if !androidActivity.MatchString(activity) {
		return errors.New("APK 没有可识别的有效启动页，无法自动启动；未安装或覆盖应用")
	}
	e.report["package_id"] = r.PackageID
	e.report["launchable_activity"] = activity
	existing, err := e.command(ctx, adb, "app-existing", "-s", r.Serial, "shell", "pm", "list", "packages", r.PackageID)
	if err != nil {
		return fmt.Errorf("无法确认已有应用，拒绝安装: %w", err)
	}
	installed := false
	for _, line := range strings.Split(string(existing), "\n") {
		line = strings.TrimSpace(line)
		if line == "package:"+r.PackageID {
			installed = true
		}
		if line != "" && !strings.HasPrefix(line, "package:") {
			return errors.New("设备应用清单无效，拒绝安装")
		}
	}
	steps := []androidStep{}
	if installed {
		paths, err := e.command(ctx, adb, "app-installed-path", "-s", r.Serial, "shell", "pm", "path", r.PackageID)
		if err != nil {
			return err
		}
		lines := strings.Split(strings.TrimSpace(string(paths)), "\n")
		if len(lines) != 1 || !strings.HasPrefix(lines[0], "package:/") {
			return errors.New("已有应用的 APK 路径不能唯一确认，拒绝覆盖；请使用独立测试模拟器")
		}
		installedPath := strings.TrimSpace(strings.TrimPrefix(lines[0], "package:"))
		digest, err := e.command(ctx, adb, "app-installed-sha256", "-s", r.Serial, "shell", "sha256sum", androidShellQuote(installedPath))
		if err != nil {
			return err
		}
		fields := strings.Fields(string(digest))
		if len(fields) != 2 || fields[0] != metadata["sha256"] {
			return errors.New("设备已装同包名的其他版本或无法核对哈希，拒绝覆盖和清数据；请使用独立测试模拟器")
		}
		e.report["installation"] = "reused-identical"
	} else {
		steps = append(steps, androidStep{Action: "install", PackageFile: r.PackageFile})
		e.report["installation"] = "pending"
	}
	steps = append(steps, androidStep{Action: "launch", Activity: activity}, androidStep{Action: "source"}, androidStep{Action: "screenshot"})
	r.Mode, r.Identity, r.Steps, r.requireTargetPage = "workflow", "operator-opened-test-device", steps, true
	if err := r.execute(ctx, e); err != nil {
		return err
	}
	if !installed {
		e.report["installation"] = "installed"
	}
	e.report["target_page_observed"] = true
	return nil
}

func androidPageContainsPackage(raw []byte, packageID string) bool {
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return false
		}
		if err != nil {
			return false
		}
		if node, ok := token.(xml.StartElement); ok {
			for _, attr := range node.Attr {
				if attr.Name.Local == "package" && attr.Value == packageID {
					return true
				}
			}
		}
	}
}
