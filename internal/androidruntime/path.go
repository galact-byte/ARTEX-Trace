// Package androidruntime resolves existing Android tools without changing the host environment.
package androidruntime

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func LookPath(name string) (string, error) {
	executable, _ := os.Executable()
	return lookPath(name, executable)
}

func lookPath(name, executable string) (string, error) {
	path, err := exec.LookPath(name)
	if err == nil || (name != "adb" && name != "aapt2") || !filepath.IsAbs(executable) {
		return path, err
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	candidate := filepath.Join(filepath.Dir(executable), "tools", "android", name)
	if path, candidateErr := exec.LookPath(candidate); candidateErr == nil {
		return path, nil
	}
	return "", err
}
