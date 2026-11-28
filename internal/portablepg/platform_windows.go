//go:build windows

package portablepg

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

// Windows initdb interpolates ANSI resource paths into bootstrap SQL.
const bootstrapEncoding = "SQL_ASCII"
const socketOptions = ""

func executableName(name string) string { return name + ".exe" }

func lockDirectory(lock *os.File) error {
	return windows.LockFileEx(windows.Handle(lock.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}

func configureCommand(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

func reportedPath(actual string) (string, error) {
	if utf8.ValidString(actual) || actual == "" {
		return actual, nil
	}
	text := []byte(actual)
	wide := make([]uint16, len(text)+1)
	count, err := windows.MultiByteToWideChar(windows.GetACP(), 0, &text[0], int32(len(text)), &wide[0], int32(len(wide)))
	if err != nil {
		return "", fmt.Errorf("解码数据库目录: %w", err)
	}
	return windows.UTF16ToString(wide[:count]), nil
}
