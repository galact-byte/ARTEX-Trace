package config

import (
	"path/filepath"
	"testing"
)

func TestRuntimeDirectories(t *testing.T) {
	path := filepath.FromSlash
	for _, tc := range []struct {
		name, platform, executable, userConfig, appDir, base, resources string
	}{
		{"portable Windows", "windows", "/portable/artex.exe", "/user/config", "", "/portable", "/portable"},
		{"portable Linux server", "linux", "/portable/artex", "/user/config", "", "/portable", "/portable"},
		{"installed Ubuntu desktop", "linux", "/opt/artex-trace/artex", "/user/.config", "", "/user/.config/ARTEXTrace", "/opt/artex-trace"},
		{"installed Ubuntu desktop ignores unrelated AppImage environment", "linux", "/opt/artex-trace/artex", "/user/用户配置", "/tmp/other.AppDir", "/user/用户配置/ARTEXTrace", "/opt/artex-trace"},
		{"macOS bundle", "darwin", "/Applications/ARTEX Trace.app/Contents/MacOS/artex", "/user/Library/Application Support", "", "/user/Library/Application Support/ARTEXTrace", "/Applications/ARTEX Trace.app/Contents/Resources"},
		{"Linux AppImage", "linux", "/tmp/artex.AppDir/usr/bin/artex", "/user/.config", "/tmp/artex.AppDir", "/user/.config/ARTEXTrace", "/tmp/artex.AppDir/usr/share/artex"},
		{"ignore unrelated AppImage environment", "linux", "/portable/artex", "/user/.config", "/tmp/other.AppDir", "/portable", "/portable"},
		{"macOS server", "darwin", "/portable/artex", "/user/config", "", "/portable", "/portable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, resources, err := runtimeDirectories(tc.platform, path(tc.executable), path(tc.userConfig), path(tc.appDir))
			if err != nil || base != path(tc.base) || resources != path(tc.resources) {
				t.Fatalf("base=%q resources=%q error=%v; want %q %q", base, resources, err, path(tc.base), path(tc.resources))
			}
		})
	}
}

func TestInstalledDesktopRejectsMissingUserDirectory(t *testing.T) {
	base, resources, err := runtimeDirectories("linux", filepath.FromSlash("/opt/artex-trace/artex"), "", "")
	if err == nil || base != "" || resources != filepath.FromSlash("/opt/artex-trace") {
		t.Fatalf("installed desktop must not write to system directories: base=%q resources=%q err=%v", base, resources, err)
	}
}

func TestPackagedDesktopRequiresUserDirectory(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		executable := filepath.FromSlash("/Applications/ARTEX Trace.app/Contents/MacOS/artex")
		appDir := ""
		if platform == "linux" {
			appDir = filepath.FromSlash("/tmp/artex.AppDir")
			executable = filepath.Join(appDir, "usr", "bin", "artex")
		}
		if _, _, err := runtimeDirectories(platform, executable, "", appDir); err == nil {
			t.Fatalf("%s desktop accepted no writable user directory", platform)
		}
	}
}
