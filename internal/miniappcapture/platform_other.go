//go:build !windows

package miniappcapture

import (
	"errors"
	"os/exec"
)

func hideCommand(*exec.Cmd)       {}
func preferencesAvailable() error { return errors.New("桌面采集仅支持Windows") }
func snapshotPreferences(string) (string, error) {
	return "", errors.New("桌面采集仅支持Windows")
}
func acquireCapture() (func(), error) { return nil, errors.New("桌面采集仅支持Windows") }
func parentWatch(int) (func() bool, func(), error) {
	return nil, nil, errors.New("桌面采集仅支持Windows")
}
