package scripts

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsWebServerPackageExcludesDesktopRuntimes(t *testing.T) {
	root, env := buildFixture(t)
	// A server build must succeed without either desktop runtime source.
	if err := os.RemoveAll(filepath.Join(root, "pgsql")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "runtime")); err != nil {
		t.Fatal(err)
	}
	args := []string{"/d", "/c", "build-windows.bat", "-skip-frontend", "-version", "dev-split", "-server"}
	out, err := run(t, "cmd.exe", args, env, root)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	zr, err := zip.OpenReader(filepath.Join(root, "dist/artex-dev-split-web-windows-amd64.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	entries := map[string]bool{}
	for _, f := range zr.File {
		path := strings.TrimPrefix(f.Name, "artex-dev-split-web-windows-amd64/")
		if strings.HasPrefix(path, "pgsql/") || strings.HasPrefix(path, "runtime/") {
			t.Errorf("desktop runtime in server: %s", path)
		}
		entries[path] = true
	}
	for _, p := range []string{"artex.exe", "start.bat", "config.example.json"} {
		if !entries[p] {
			t.Errorf("missing server entry: %s", p)
		}
	}
}

func TestWindowsDesktopBuildRequiresBundledWebView(t *testing.T) {
	root, env := buildFixture(t)
	args := []string{"/d", "/c", "build-windows.bat", "-skip-frontend", "-version", "dev-no-runtime"}
	out, err := run(t, "cmd.exe", args, env, root)
	if err == nil {
		t.Fatalf("desktop build without bundled runtime accepted: %s", out)
	}
	if !strings.Contains(out, "webview-dir") {
		t.Fatalf("missing actionable runtime error: %s", out)
	}
}
