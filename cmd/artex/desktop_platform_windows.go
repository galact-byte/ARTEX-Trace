//go:build windows && desktop

package main

import "golang.org/x/sys/windows"

const desktopDisableSignalHandler = true

func desktopError(err error, logPath string) {
	text := "ARTEX Trace 无法启动：\n\n" + err.Error()
	if logPath != "" {
		text += "\n\n诊断日志：" + logPath
	}
	_, _ = windows.MessageBox(0, windows.StringToUTF16Ptr(text), windows.StringToUTF16Ptr("ARTEX Trace"), windows.MB_OK|windows.MB_ICONERROR)
}
