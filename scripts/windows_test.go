package scripts

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/internal/windowsbuild"
)

// The test executable stands in only for the external compiler or supervised app.
func TestMain(m *testing.M) {
	if os.Getenv("ARTEX_SCRIPT_HELPER") == "1" {
		if os.Getenv("ARTEX_HELPER_MODE") == "compiler" {
			if len(os.Args) > 2 && os.Args[1] == "run" {
				root, _ := os.Getwd()
				if err := windowsbuild.Execute(context.Background(), root, os.Args[3:]); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				os.Exit(0)
			}
			if os.Getenv("ARTEX_EXPECT_OFFLINE") == "1" && os.Getenv("GOPROXY") != "off" {
				os.Exit(98)
			}
			if strings.EqualFold(strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"), "node") {
				_ = os.MkdirAll("out/_next", 0700)
				_ = os.WriteFile("out/index.html", []byte("fresh export"), 0600)
				_ = os.WriteFile("out/_next/fresh.js", []byte("fresh asset"), 0600)
				os.Exit(0)
			}
			if os.Getenv("ARTEX_FAIL_COMPILE") == "1" {
				os.Exit(17)
			}
			for i, a := range os.Args {
				if a == "-o" && i+1 < len(os.Args) {
					_ = os.WriteFile(os.Args[i+1], []byte("fixture executable"), 0600)
					os.Exit(0)
				}
			}
			os.Exit(2)
		}
		path := os.Getenv("ARTEX_HELPER_STATE")
		old, _ := os.ReadFile(path)
		count := strings.Count(string(old), "\n")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(99)
		}
		b, _ := json.Marshal(os.Args[1:])
		_, _ = f.Write(append(b, '\n'))
		_ = f.Close()
		codes := strings.Split(os.Getenv("ARTEX_HELPER_CODES"), ",")
		if count >= len(codes) {
			count = len(codes) - 1
		}
		code, _ := strconv.Atoi(codes[count])
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func put(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	put(t, dst, b)
}
func windowsOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("Windows integration test")
	}
}
func run(t *testing.T, executable string, args []string, env []string, dir string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	if runtime.GOOS == "windows" {
		cmd.Cancel = func() error {
			return exec.Command("taskkill.exe", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F").Run()
		}
	}
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = time.Second
	b, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("process timed out: %s", b)
	}
	return string(b), err
}
func buildFixture(t *testing.T) (string, []string) {
	t.Helper()
	windowsOnly(t)
	root := filepath.Join(t.TempDir(), "中文 build space!")
	for p, data := range map[string]string{"pgsql/bin/postgres.exe": "fixture pg", "pgsql/bin/pg_ctl.exe": "fixture pgctl", "pgsql/bin/initdb.exe": "fixture initdb", "pgsql/lib/runtime.dll": "fixture runtime", "pgsql/server_license.txt": "fixture PostgreSQL license", "pgsql/commandlinetools_3rd_party_licenses.txt": "fixture third party licenses", "THIRD_PARTY_NOTICES.md": "fixture component notices", "pgsql/share/postgres.bki": "fixture catalog", "server/webui/dist/index.html": "<html>fixture</html>", "server/webui/dist/_next/a.js": "fixture", "skills/example/SKILL.md": "fixture skill", "config.example.json": `{"skill_dir":"/opt/artex/skills"}`, "LICENSE": "fixture license", "start.bat": "@exit /b 0"} {
		put(t, filepath.Join(root, p), []byte(data))
	}
	for p, data := range map[string]string{"runtime/webview2/msedgewebview2.exe": "fixture WebView2", "runtime/webview2/LICENSE.txt": "fixture Microsoft license"} {
		put(t, filepath.Join(root, p), []byte(data))
	}
	b, err := os.ReadFile("../build-windows.bat")
	if err != nil {
		t.Fatalf("Windows build entry is unavailable: %v", err)
	}
	put(t, filepath.Join(root, "build-windows.bat"), b)
	exe, _ := os.Executable()
	tools := filepath.Join(root, "tools")
	copyFile(t, exe, filepath.Join(tools, "go.exe"))
	copyFile(t, exe, filepath.Join(tools, "node.exe"))
	return root, []string{"PATH=" + tools + string(os.PathListSeparator) + os.Getenv("PATH"), "ARTEX_SCRIPT_HELPER=1", "ARTEX_HELPER_MODE=compiler"}
}
func buildArgs(root, version string) []string {
	return []string{"/d", "/c", "build-windows.bat", "-skip-frontend", "-version", version, "-webview-dir", filepath.Join(root, "runtime/webview2")}
}

func TestWindowsBuildPackagesRequiredFiles(t *testing.T) {
	root, env := buildFixture(t)
	out, err := run(t, "cmd.exe", buildArgs(root, "dev-trace"), env, root)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	archive := filepath.Join(root, "dist/artex-dev-trace-desktop-windows-amd64.zip")
	zr, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
		if strings.HasSuffix(f.Name, "/config.example.json") {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(r)
			_ = r.Close()
			if err != nil {
				t.Fatal(err)
			}
			var config map[string]any
			if err := json.Unmarshal(data, &config); err != nil {
				t.Fatal(err)
			}
			if config["skill_dir"] != "skills" {
				t.Fatalf("nonportable skill directory: %v", config["skill_dir"])
			}
		}
	}
	for _, n := range []string{"artex.exe", "start.bat", "config.example.json", "LICENSE", "THIRD_PARTY_NOTICES.md", "pgsql/server_license.txt", "pgsql/commandlinetools_3rd_party_licenses.txt", "skills/example/SKILL.md", "pgsql/bin/postgres.exe", "pgsql/lib/runtime.dll", "pgsql/share/postgres.bki"} {
		if !names["artex-dev-trace-desktop-windows-amd64/"+n] {
			t.Errorf("missing package entry %s: %v", n, names)
		}
	}
	b, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(b)
	sums, err := os.ReadFile(filepath.Join(root, "dist/SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sums), hex.EncodeToString(digest[:])+"  artex-dev-trace-desktop-windows-amd64.zip") {
		t.Fatalf("invalid checksum: %s", sums)
	}
}
func TestWindowsOfflinePackageIncludesRuntimeAndLicense(t *testing.T) {
	root, env := buildFixture(t)
	webview := filepath.Join(root, "fixed runtime")
	put(t, filepath.Join(webview, "msedgewebview2.exe"), []byte("fixture runtime"))
	put(t, filepath.Join(webview, "LICENSE.txt"), []byte("fixture Microsoft license"))
	args := append(buildArgs(root, "dev-trace"), "-webview-dir", webview)
	out, err := run(t, "cmd.exe", args, env, root)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	zr, err := zip.OpenReader(filepath.Join(root, "dist/artex-dev-trace-desktop-windows-amd64.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	entries := map[string]bool{}
	for _, f := range zr.File {
		entries[f.Name] = true
	}
	for _, name := range []string{"runtime/webview2/msedgewebview2.exe", "runtime/webview2/LICENSE.txt"} {
		if !entries["artex-dev-trace-desktop-windows-amd64/"+name] {
			t.Errorf("missing offline component: %s", name)
		}
	}
}

func TestWindowsBuildRejectsUnlicensedRuntime(t *testing.T) {
	root, env := buildFixture(t)
	if err := os.Remove(filepath.Join(root, "pgsql/server_license.txt")); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "cmd.exe", buildArgs(root, "dev-trace"), env, root)
	if err == nil {
		t.Fatalf("unlicensed runtime was packaged: %s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "dist/artex-dev-trace-desktop-windows-amd64.zip")); !os.IsNotExist(err) {
		t.Fatal("invalid runtime published an archive")
	}
}

func TestWindowsBuildPreservesExistingArchive(t *testing.T) {
	root, env := buildFixture(t)
	p := filepath.Join(root, "dist/artex-dev-trace-desktop-windows-amd64.zip")
	put(t, p, []byte("keep"))
	out, err := run(t, "cmd.exe", buildArgs(root, "dev-trace"), env, root)
	if err == nil {
		t.Fatalf("overwriting a release must fail: %s", out)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "keep" {
		t.Fatal("existing archive changed")
	}
}
func TestWindowsBuildFailureDoesNotPublishArchive(t *testing.T) {
	root, env := buildFixture(t)
	env = append(env, "ARTEX_FAIL_COMPILE=1")
	out, err := run(t, "cmd.exe", buildArgs(root, "dev-trace"), env, root)
	if err == nil {
		t.Fatalf("compiler failure must propagate: %s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "dist/artex-dev-trace-desktop-windows-amd64.zip")); !os.IsNotExist(err) {
		t.Fatal("failed build published an archive")
	}
}
func TestWindowsBuildRejectsUnsafeVersion(t *testing.T) {
	root, env := buildFixture(t)
	out, err := run(t, "cmd.exe", buildArgs(root, "../outside"), env, root)
	if err == nil {
		t.Fatalf("unsafe version accepted: %s", out)
	}
}
func TestWindowsStartLifecycle(t *testing.T) {
	windowsOnly(t)
	for _, tc := range []struct {
		name, codes string
		count, exit int
	}{{"normal", "0", 1, 0}, {"update", "75,0", 2, 0}, {"crash limit", "23", 4, 23}} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "中文 start space!")
			copyFile(t, "../start.bat", filepath.Join(root, "start.bat"))
			exe, _ := os.Executable()
			copyFile(t, exe, filepath.Join(root, "artex.exe"))
			state := filepath.Join(root, "calls.jsonl")
			env := []string{"ARTEX_SCRIPT_HELPER=1", "ARTEX_HELPER_MODE=app", "ARTEX_HELPER_STATE=" + state, "ARTEX_HELPER_CODES=" + tc.codes}
			out, err := run(t, "cmd.exe", []string{"/d", "/c", "start.bat", "-addr", "127.0.0.1:9000", "keep!literal"}, env, root)
			got := 0
			if err != nil {
				if e, ok := err.(*exec.ExitError); ok {
					got = e.ExitCode()
				} else {
					t.Fatal(err)
				}
			}
			if got != tc.exit {
				t.Fatalf("exit=%d want=%d: %s", got, tc.exit, out)
			}
			b, err := os.ReadFile(state)
			if err != nil {
				t.Fatalf("helper did not run: %v: %s", err, out)
			}
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			if len(lines) != tc.count {
				t.Fatalf("starts=%d want=%d", len(lines), tc.count)
			}
			for _, line := range lines {
				var args []string
				if err := json.Unmarshal([]byte(line), &args); err != nil {
					t.Fatal(err)
				}
				if fmt.Sprint(args) != "[-addr 127.0.0.1:9000 keep!literal]" {
					t.Fatalf("arguments corrupted: %q", args)
				}
			}
		})
	}
}

func TestWindowsBuildRefreshesFrontend(t *testing.T) {
	root, env := buildFixture(t)
	put(t, filepath.Join(root, "web/node_modules/next/dist/bin/next"), []byte("fixture"))
	put(t, filepath.Join(root, "server/webui/dist/stale.js"), []byte("stale"))
	args := []string{"/d", "/c", "build-windows.bat", "-webview-dir", filepath.Join(root, "runtime/webview2")}
	out, err := run(t, "cmd.exe", args, env, root)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(root, "server/webui/dist/_next/fresh.js"))
	if err != nil || string(b) != "fresh asset" {
		t.Fatalf("frontend copy: %s %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(root, "server/webui/dist/stale.js")); !os.IsNotExist(err) {
		t.Fatal("stale embedded resource retained")
	}
}
func TestWindowsBuildChecksumFailureDoesNotPublish(t *testing.T) {
	root, env := buildFixture(t)
	if err := os.MkdirAll(filepath.Join(root, "dist/SHA256SUMS"), 0700); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "cmd.exe", buildArgs(root, "dev-trace"), env, root)
	if err == nil {
		t.Fatalf("checksum failure ignored: %s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "dist/artex-dev-trace-desktop-windows-amd64.zip")); !os.IsNotExist(err) {
		t.Fatal("checksum failure left a published archive")
	}
}
func TestWindowsBuildWithoutRestoreUsesOfflineCompiler(t *testing.T) {
	root, env := buildFixture(t)
	env = append(env, "ARTEX_EXPECT_OFFLINE=1")
	out, err := run(t, "cmd.exe", buildArgs(root, "dev-trace"), env, root)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
func TestWindowsBuildPreservesOtherChecksums(t *testing.T) {
	root, env := buildFixture(t)
	path := filepath.Join(root, "dist/SHA256SUMS")
	put(t, path, []byte("existing-hash  older-release.zip\n"))
	out, err := run(t, "cmd.exe", buildArgs(root, "dev-trace"), env, root)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), "existing-hash  older-release.zip\n") || !strings.Contains(string(b), "  artex-dev-trace-desktop-windows-amd64.zip\n") {
		t.Fatalf("checksum history lost: %s", b)
	}
}

func TestWindowsBuildReplacesStaleChecksum(t *testing.T) {
	root, env := buildFixture(t)
	path := filepath.Join(root, "dist/SHA256SUMS")
	put(t, path, []byte("stale-hash  artex-dev-trace-desktop-windows-amd64.zip\n"))
	out, err := run(t, "cmd.exe", buildArgs(root, "dev-trace"), env, root)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "stale-hash") || strings.Count(string(b), "artex-dev-trace-desktop-windows-amd64.zip") != 1 {
		t.Fatalf("ambiguous checksums: %s", b)
	}
}

func TestWindowsBuildRejectsMissingFrontend(t *testing.T) {
	root, env := buildFixture(t)
	if err := os.Remove(filepath.Join(root, "server/webui/dist/index.html")); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "cmd.exe", buildArgs(root, "dev-trace"), env, root)
	if err == nil {
		t.Fatalf("missing frontend accepted: %s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "dist/artex-dev-trace-desktop-windows-amd64.zip")); !os.IsNotExist(err) {
		t.Fatal("published a build without its UI")
	}
}

func TestWindowsStartMissingExecutable(t *testing.T) {
	windowsOnly(t)
	root := t.TempDir()
	copyFile(t, "../start.bat", filepath.Join(root, "start.bat"))
	out, err := run(t, "cmd.exe", []string{"/d", "/c", "start.bat"}, nil, root)
	if err == nil {
		t.Fatalf("missing app accepted: %s", out)
	}
}
