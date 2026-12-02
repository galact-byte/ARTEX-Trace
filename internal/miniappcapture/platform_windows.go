//go:build windows

package miniappcapture

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func hideCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}
func preferencesAvailable() error {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\JavaSoft\Prefs`, registry.READ)
	if err != nil {
		return errors.New("未找到已有Java用户配置；不会创建全局配置或自动激活Burp")
	}
	return key.Close()
}
func acquireCapture() (func(), error) {
	name, _ := windows.UTF16PtrFromString(`Local\ARTEXTrace-MiniappCapture`)
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, errors.New("另一个小程序临时采集会话正在运行或锁不可用")
	}
	return func() { _ = windows.CloseHandle(h) }, nil
}

// snapshotPreferences never invokes Java's registry implementation or requests write access.
func snapshotPreferences(dir string) (string, error) {
	var data strings.Builder
	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	var walk func(string) error
	walk = func(path string) error {
		key, err := registry.OpenKey(registry.CURRENT_USER, `Software\JavaSoft\Prefs\`+path, registry.READ)
		if err != nil {
			return err
		}
		defer key.Close()
		names, err := key.ReadValueNames(-1)
		if err != nil {
			return err
		}
		for _, name := range names {
			value, _, err := key.GetStringValue(name)
			if err != nil {
				return err
			}
			fmt.Fprintf(&data, "%s\t%s\t%s\n", encode(path), encode(name), encode(value))
			if data.Len() > 8*1024*1024 {
				return errors.New("已有Burp设置超过快照上限")
			}
		}
		children, err := key.ReadSubKeyNames(-1)
		if err != nil {
			return err
		}
		for _, name := range children {
			if err := walk(path + `\` + name); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk("burp"); err != nil {
		return "", errors.New("无法只读访问现有Burp设置；不会创建配置或激活软件")
	}
	file := filepath.Join(dir, "private-preferences.snapshot")
	if err := os.WriteFile(file, []byte(data.String()), 0600); err != nil {
		return "", err
	}
	return file, nil
}
func parentWatch(pid int) (func() bool, func(), error) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return nil, nil, err
	}
	return func() bool {
		state, err := windows.WaitForSingleObject(h, 0)
		return err == nil && state == uint32(windows.WAIT_TIMEOUT)
	}, func() { _ = windows.CloseHandle(h) }, nil
}
