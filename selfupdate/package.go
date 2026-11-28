package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// SchemaEpoch changes whenever a release cannot safely share data with its predecessor.
// Such releases must use an explicit backup/migration flow, never binary-only rollback.
const SchemaEpoch = 1
const RuntimeEpoch = 1

const maxManifestSize = 1 << 20
const maxPackageFiles = 20000
const maxPackageBytes int64 = 1 << 30

type packageFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type packageManifest struct {
	Format       int           `json:"format"`
	Version      string        `json:"version"`
	Delivery     string        `json:"delivery"`
	OS           string        `json:"os"`
	Arch         string        `json:"arch"`
	SchemaEpoch  int           `json:"schema_epoch"`
	RuntimeEpoch int           `json:"runtime_epoch"`
	Files        []packageFile `json:"files"`
}

// WritePackageManifest freezes the program-owned portion of a release package.
// Runtime files and launch scripts remain installer-owned and are not replaced.
func WritePackageManifest(directory, version, delivery, system, arch string) error {
	manifest := packageManifest{Format: 1, Version: version, Delivery: delivery, OS: system, Arch: arch, SchemaEpoch: SchemaEpoch, RuntimeEpoch: RuntimeEpoch}
	err := filepath.WalkDir(directory, func(filename string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(directory, filename)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(relative)
		if name == "update-manifest.json" || !managedPath(name) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("程序资源不是普通文件: %s", name)
		}
		digest, err := fileSHA256(filename)
		if err != nil {
			return err
		}
		manifest.Files = append(manifest.Files, packageFile{Path: name, SHA256: digest, Size: info.Size()})
		return nil
	})
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "update-manifest.json"), data, 0644)
}

// Only program-owned files are replaceable. User configuration, databases and
// runtimes are never extracted into the installation. Runtime ABI changes require
// a separate installer, guarded by RuntimeEpoch.
func managedPath(name string) bool {
	if name != path.Clean(name) || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") {
		return false
	}
	switch name {
	case "artex", "artex.exe", "update-manifest.json", "LICENSE", "THIRD_PARTY_NOTICES.md", "README.md", "config.example.json":
		return true
	}
	return strings.HasPrefix(name, "skills/") || strings.HasPrefix(name, "licenses/")
}

func walkPackage(archive string, visit func(string, os.FileMode, int64, io.Reader) error) error {
	count := 0
	member := func(name string, mode os.FileMode, size int64, reader io.Reader) error {
		count++
		if count > maxPackageFiles {
			return fmt.Errorf("发布包文件数量超过限制")
		}
		name = strings.TrimSuffix(name, "/")
		if name == "" || name != path.Clean(name) || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") {
			return fmt.Errorf("非法发布包路径 %q", name)
		}
		// Every supported portable package has exactly one outer directory.
		_, rel, ok := strings.Cut(name, "/")
		if !ok {
			if mode.IsDir() {
				return nil
			}
			return fmt.Errorf("发布包缺少根目录")
		}
		if mode.IsDir() {
			return nil
		}
		return visit(rel, mode, size, reader)
	}
	if strings.HasSuffix(archive, ".zip") || strings.Contains(archive, ".zip.") {
		z, err := zip.OpenReader(archive)
		if err != nil {
			return err
		}
		defer z.Close()
		for _, f := range z.File {
			r, err := f.Open()
			if err != nil {
				return err
			}
			err = member(f.Name, f.Mode(), int64(f.UncompressedSize64), r)
			closeErr := r.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
		}
		return nil
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		mode := h.FileInfo().Mode()
		if err := member(h.Name, mode, h.Size, tr); err != nil {
			return err
		}
	}
}

func readPackageManifest(archive string, version, delivery string) (packageManifest, error) {
	var manifest packageManifest
	found := false
	err := walkPackage(archive, func(name string, mode os.FileMode, size int64, r io.Reader) error {
		if name != "update-manifest.json" {
			return nil
		}
		if found || !mode.IsRegular() || size <= 0 || size > maxManifestSize {
			return fmt.Errorf("无效或重复的更新清单")
		}
		found = true
		data, err := io.ReadAll(io.LimitReader(r, maxManifestSize+1))
		if err != nil {
			return err
		}
		if len(data) > maxManifestSize {
			return fmt.Errorf("更新清单过大")
		}
		return json.Unmarshal(data, &manifest)
	})
	if err != nil {
		return manifest, err
	}
	if !found || manifest.Format != 1 || manifest.Version != version || manifest.Delivery != delivery || manifest.OS != runtime.GOOS || manifest.Arch != runtime.GOARCH {
		return manifest, fmt.Errorf("发布包缺少匹配本机版本与交付形态的更新清单")
	}
	if manifest.SchemaEpoch != SchemaEpoch || manifest.RuntimeEpoch != RuntimeEpoch {
		return manifest, fmt.Errorf("新版本需要不兼容的数据或运行时迁移，请使用发行说明中的备份升级流程")
	}
	seen := map[string]bool{}
	var total int64
	for _, f := range manifest.Files {
		if !managedPath(f.Path) || f.Path == "update-manifest.json" || seen[strings.ToLower(f.Path)] || !isHexSHA256(f.SHA256) || f.Size < 0 || f.Size > maxBinarySize {
			return manifest, fmt.Errorf("非法更新文件 %q", f.Path)
		}
		seen[strings.ToLower(f.Path)] = true
		total += f.Size
	}
	binary := "artex"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if len(seen) == 0 || len(seen) > maxPackageFiles || !seen[binary] || total > maxPackageBytes {
		return manifest, fmt.Errorf("更新文件集合无效或过大")
	}
	return manifest, nil
}

func extractManaged(archive, destination string, manifest packageManifest) error {
	wanted := map[string]packageFile{}
	for _, f := range manifest.Files {
		wanted[f.Path] = f
	}
	seen := map[string]bool{}
	err := walkPackage(archive, func(name string, mode os.FileMode, size int64, r io.Reader) error {
		file, ok := wanted[name]
		if !ok {
			return nil
		}
		if seen[name] || !mode.IsRegular() || size != file.Size {
			return fmt.Errorf("更新成员重复、不是普通文件或大小错误: %s", name)
		}
		seen[name] = true
		target := filepath.Join(destination, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, io.LimitReader(r, file.Size+1))
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if n != file.Size {
			return fmt.Errorf("解压大小不匹配: %s", name)
		}
		digest, err := fileSHA256(target)
		if err != nil {
			return err
		}
		if !strings.EqualFold(digest, file.SHA256) {
			return fmt.Errorf("更新文件摘要不匹配: %s", name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(seen) != len(wanted) {
		return fmt.Errorf("发布包缺少更新清单中的文件")
	}
	return nil
}
