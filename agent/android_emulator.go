package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func androidOnlineDevices(raw []byte) (online []string, seen bool) {
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || !androidSerial.MatchString(fields[0]) {
			continue
		}
		switch fields[1] {
		case "device":
			online = append(online, fields[0])
			seen = true
		case "offline", "unauthorized", "recovery", "sideload":
			seen = true
		}
	}
	return
}

func runningMuMuEndpoint(raw []byte, selected string) (string, error) {
	var instances map[string]struct {
		ErrorCode int    `json:"error_code"`
		Started   bool   `json:"is_android_started"`
		Host      string `json:"adb_host_ip"`
		Port      int    `json:"adb_port"`
	}
	if err := json.Unmarshal(raw, &instances); err != nil {
		return "", fmt.Errorf("无法解析模拟器实例信息: %w", err)
	}
	var candidates []string
	for _, instance := range instances {
		if instance.ErrorCode != 0 || !instance.Started {
			continue
		}
		if instance.Host != "127.0.0.1" || instance.Port < 1 || instance.Port > 65535 {
			return "", errors.New("运行中的模拟器未提供有效的本机 ADB 地址，不自动连接")
		}
		address := instance.Host + ":" + strconv.Itoa(instance.Port)
		if selected == "" || selected == address {
			candidates = append(candidates, address)
		}
	}
	if len(candidates) != 1 {
		return "", fmt.Errorf("找到 %d 个匹配的运行中模拟器，请打开一台测试模拟器，多台时明确选择设备", len(candidates))
	}
	return candidates[0], nil
}

func connectRunningMuMu(ctx context.Context, e *clientEvidence, adb, selected string) ([]byte, error) {
	manager, err := exec.LookPath("MuMuManager.exe")
	if err != nil {
		if runtime.GOOS != "windows" {
			return nil, errors.New("未找到在线 ADB 设备；请先打开并授权测试模拟器")
		}
		// Resolve only an already running installation; do not scan disks, start instances or alter host PATH.
		raw, err := e.command(ctx, "powershell.exe", "emulator-runtime", "-NoProfile", "-NonInteractive", "-Command", `Get-CimInstance Win32_Process -Filter "Name='MuMuNxMain.exe' OR Name='MuMuNxService.exe'" | Select-Object -ExpandProperty ExecutablePath | Where-Object { $_ } | ForEach-Object { Split-Path -Parent $_ } | Sort-Object -Unique`)
		if err != nil {
			return nil, fmt.Errorf("无法定位正在运行的模拟器: %w", err)
		}
		paths := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(paths) != 1 || !filepath.IsAbs(strings.TrimSpace(paths[0])) {
			return nil, errors.New("未找到唯一的运行中 MuMu 安装；请先打开并授权测试模拟器")
		}
		manager = filepath.Join(strings.TrimSpace(paths[0]), "MuMuManager.exe")
	}
	raw, err := e.command(ctx, manager, "emulator-instances", "info", "--vmindex", "all")
	if err != nil {
		return nil, fmt.Errorf("无法读取运行中模拟器: %w", err)
	}
	address, err := runningMuMuEndpoint(raw, selected)
	if err != nil {
		return nil, err
	}
	if _, err := e.command(ctx, adb, "emulator-connect", "connect", address); err != nil {
		return nil, fmt.Errorf("无法连接测试模拟器: %w", err)
	}
	return e.command(ctx, adb, "app-connected-devices", "devices", "-l")
}
