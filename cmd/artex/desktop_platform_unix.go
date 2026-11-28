//go:build desktop && (linux || darwin)

package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const desktopDisableSignalHandler = false

func desktopBrowserArgs() []string { return nil }

func desktopError(err error, logPath string) {
	text := "ARTEX Trace 无法启动：\n\n" + err.Error()
	if logPath != "" {
		text += "\n\n诊断日志：" + logPath
	}
	fmt.Fprintln(os.Stderr, text)
	if app := application.Get(); app != nil {
		dialog := app.Dialog.Error()
		dialog.SetTitle("ARTEX Trace")
		dialog.Message = text
		dialog.Show()
		return
	}
	if runtime.GOOS == "darwin" {
		_ = exec.Command("/usr/bin/osascript", "-e", "on run argv\n display alert \"ARTEX Trace\" message (item 1 of argv) as critical\nend run", text).Run()
	} else if tool, err := exec.LookPath("zenity"); err == nil {
		_ = exec.Command(tool, "--error", "--title=ARTEX Trace", "--text="+text).Run()
	}
}
