// Package windowsbuild builds the Windows release using only Go and Node.js.
package windowsbuild

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Autumn-27/artex/selfupdate"
)

func Execute(ctx context.Context, root string, args []string) error {
	flags := flag.NewFlagSet("build-windows", flag.ContinueOnError)
	version := flags.String("version", "dev-trace", "构建版本")
	arch := flags.String("arch", "amd64", "目标 Windows 架构")
	skip := flags.Bool("skip-frontend", false, "复用已导出的内嵌前端")
	restore := flags.Bool("restore", false, "允许恢复锁定依赖")
	serverBuild := flags.Bool("server", false, "构建不含桌面窗口和便携数据库的服务器程序")
	postgresDir := flags.String("postgres-dir", "", "PostgreSQL 程序目录，含 bin、lib 和 share")
	webviewDir := flags.String("webview-dir", "", "桌面客户端必需的固定版本 WebView2 运行时目录")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("未知参数：%v", flags.Args())
	}
	if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`).MatchString(*version) {
		return errors.New("版本不能包含路径或特殊字符")
	}
	if *arch != "amd64" && *arch != "arm64" {
		return errors.New("不支持的 Windows 架构，仅允许 amd64 或 arm64")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	kind := "desktop"
	if *serverBuild {
		kind = "web"
	} else if *webviewDir == "" {
		return errors.New("桌面客户端需附带 WebView2，请指定 -webview-dir")
	}
	name := "artex-" + *version + "-" + kind + "-windows-" + *arch
	dist := filepath.Join(root, "dist")
	archive := filepath.Join(dist, name+".zip")
	if _, err := os.Stat(archive); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("发布包已存在或无法访问，拒绝覆盖：%s", archive)
	}
	for _, p := range []string{"start.bat", "config.example.json", "LICENSE", "skills"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			return err
		}
	}
	env := os.Environ()
	if !*restore {
		env = withEnv(env, "GOPROXY=off", "GOTOOLCHAIN=local")
	}
	if !*skip {
		web := filepath.Join(root, "web")
		if *restore {
			if err := command(ctx, web, env, "cmd.exe", "/d", "/c", "npm.cmd", "ci", "--no-audit", "--no-fund"); err != nil {
				return err
			}
		}
		next := filepath.Join(web, "node_modules", "next", "dist", "bin", "next")
		if _, err := os.Stat(next); err != nil {
			return errors.New("缺少前端依赖；请恢复依赖或使用 -restore")
		}
		if err := command(ctx, web, withEnv(env, "NEXT_EXPORT=1"), "node", next, "build"); err != nil {
			return err
		}
		out := filepath.Join(web, "out")
		if _, err := os.Stat(filepath.Join(out, "index.html")); err != nil {
			return err
		}
		embedded := filepath.Join(root, "server", "webui", "dist")
		if err := os.RemoveAll(embedded); err != nil {
			return err
		}
		if err := copyTree(out, embedded); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(root, "server", "webui", "dist", "index.html")); err != nil {
		return errors.New("缺少内嵌前端 index.html，拒绝生成没有界面的发行包")
	}
	if err := os.MkdirAll(dist, 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dist, ".build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	pkg := filepath.Join(stage, name)
	if err := os.Mkdir(pkg, 0755); err != nil {
		return err
	}
	env = withEnv(env, "GOOS=windows", "GOARCH="+*arch, "CGO_ENABLED=0")
	tags := "embedui"
	linkFlags := "-s -w -buildid= -X main.version=" + *version
	if !*serverBuild {
		tags += ",desktop"
		linkFlags += " -H windowsgui"
	}
	if err := command(ctx, root, env, "go", "build", "-tags", tags, "-trimpath", "-ldflags", linkFlags, "-o", filepath.Join(pkg, "artex.exe"), "./cmd/artex"); err != nil {
		return err
	}
	for _, p := range []string{"start.bat", "config.example.json", "LICENSE", "THIRD_PARTY_NOTICES.md"} {
		if err := copyFile(filepath.Join(root, p), filepath.Join(pkg, p)); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(root, "README.md")); err == nil {
		if err := copyFile(filepath.Join(root, "README.md"), filepath.Join(pkg, "README.md")); err != nil {
			return err
		}
	}
	configPath := filepath.Join(pkg, "config.example.json")
	b, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	var config map[string]any
	if err := json.Unmarshal(b, &config); err != nil {
		return err
	}
	if config == nil {
		return errors.New("示例配置必须是 JSON 对象")
	}
	config["skill_dir"] = "skills"
	b, err = json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(configPath, b, 0644); err != nil {
		return err
	}
	if err := copyTree(filepath.Join(root, "skills"), filepath.Join(pkg, "skills")); err != nil {
		return err
	}
	if !*serverBuild {
		if *postgresDir == "" {
			*postgresDir = filepath.Join(root, "pgsql")
		}
		for _, p := range []string{"bin/initdb.exe", "bin/pg_ctl.exe", "bin/postgres.exe", "share/postgres.bki", "server_license.txt", "commandlinetools_3rd_party_licenses.txt"} {
			if _, err := os.Stat(filepath.Join(*postgresDir, p)); err != nil {
				return fmt.Errorf("桌面包需要完整 PostgreSQL 程序目录（-postgres-dir）：%w", err)
			}
		}
		// Only program components are distributable. Never copy an existing
		// cluster, credentials or arbitrary launch scripts from a source bundle.
		for _, dir := range []string{"bin", "lib", "share"} {
			if err := copyTree(filepath.Join(*postgresDir, dir), filepath.Join(pkg, "pgsql", dir)); err != nil {
				return err
			}
		}
		for _, notice := range []string{"server_license.txt", "commandlinetools_3rd_party_licenses.txt"} {
			if err := copyFile(filepath.Join(*postgresDir, notice), filepath.Join(pkg, "pgsql", notice)); err != nil {
				return err
			}
		}
		if *webviewDir != "" {
			for _, file := range []string{"msedgewebview2.exe", "LICENSE.txt"} {
				if _, err := os.Stat(filepath.Join(*webviewDir, file)); err != nil {
					return fmt.Errorf("固定版 WebView2 缺少必需文件：%w", err)
				}
			}
			if err := copyTree(*webviewDir, filepath.Join(pkg, "runtime", "webview2")); err != nil {
				return err
			}
		}
	}
	delivery := "desktop"
	if *serverBuild {
		delivery = "web"
	}
	if err := selfupdate.WritePackageManifest(pkg, *version, delivery, "windows", *arch); err != nil {
		return err
	}
	stagedZip := filepath.Join(stage, name+".zip")
	if err := zipTree(pkg, stagedZip, name); err != nil {
		return err
	}
	sums := filepath.Join(dist, "SHA256SUMS")
	old, err := os.ReadFile(sums)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.Open(stagedZip)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	_ = f.Close()
	if err != nil {
		return err
	}
	var lines []string
	for _, line := range strings.Split(string(old), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && (len(fields) < 2 || strings.TrimPrefix(fields[len(fields)-1], "*") != name+".zip") {
			lines = append(lines, strings.TrimSuffix(line, "\r"))
		}
	}
	lines = append(lines, fmt.Sprintf("%x  %s.zip", hash.Sum(nil), name))
	stagedSums := filepath.Join(stage, "SHA256SUMS")
	if err := os.WriteFile(stagedSums, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		return err
	}
	// Exclusive creation prevents a concurrent build from replacing an existing release.
	dest, err := os.OpenFile(archive, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	src, err := os.Open(stagedZip)
	if err != nil {
		_ = dest.Close()
		_ = os.Remove(archive)
		return err
	}
	_, copyErr := io.Copy(dest, src)
	_ = src.Close()
	closeErr := dest.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		_ = os.Remove(archive)
		return err
	}
	if err := os.Rename(stagedSums, sums); err != nil {
		_ = os.Remove(archive)
		return err
	}
	fmt.Printf("ARTEX Trace Windows 发布包：%s\nSHA256：%x\n", archive, hash.Sum(nil))
	return nil
}

func withEnv(env []string, values ...string) []string {
	result := append([]string(nil), env...)
	for _, value := range values {
		key := strings.SplitN(value, "=", 2)[0]
		filtered := result[:0]
		for _, old := range result {
			if !strings.EqualFold(strings.SplitN(old, "=", 2)[0], key) {
				filtered = append(filtered, old)
			}
		}
		result = append(filtered, value)
	}
	return result
}
func command(ctx context.Context, dir string, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s 失败：%w", name, err)
	}
	return nil
}
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("发布目录不接受符号链接：%s", path)
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		return copyFile(path, target)
	})
}
func zipTree(root, target, prefix string) error {
	f, err := os.Create(target)
	if err != nil {
		return err
	}
	z := zip.NewWriter(f)
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		w, err := z.Create(prefix + "/" + filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		r, err := os.Open(path)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, r)
		return errors.Join(err, r.Close())
	})
	return errors.Join(walkErr, z.Close(), f.Close())
}
