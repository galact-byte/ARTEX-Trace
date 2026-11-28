package selfupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func copyCandidate(source, destination string) error {
	r, err := os.Open(source)
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func validateExistingFiles(p Paths, next packageManifest) error {
	var installed packageManifest
	data, err := os.ReadFile(filepath.Join(p.Dir, "update-manifest.json"))
	if err == nil {
		if len(data) > maxManifestSize || json.Unmarshal(data, &installed) != nil {
			return fmt.Errorf("当前安装的更新清单损坏，请手动恢复")
		}
		if installed.SchemaEpoch != SchemaEpoch || installed.RuntimeEpoch != RuntimeEpoch {
			return fmt.Errorf("当前安装不兼容自动升级")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	old := map[string]string{}
	for _, f := range installed.Files {
		old[f.Path] = f.SHA256
	}
	for _, f := range next.Files {
		if err := checkInstallPath(p.Dir, f.Path); err != nil {
			return err
		}
		target := filepath.Join(p.Dir, filepath.FromSlash(f.Path))
		info, err := os.Lstat(target)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("目标不是普通文件: %s", f.Path)
		}
		// Executable replacement was explicitly requested. Resource edits must not
		// overwrite a customized skill or license without a separate user decision.
		if f.Path == filepath.Base(p.Current) || f.Path == "update-manifest.json" {
			continue
		}
		digest, err := fileSHA256(target)
		if err != nil {
			return err
		}
		previous, owned := old[f.Path]
		if !strings.EqualFold(digest, f.SHA256) && (!owned || !strings.EqualFold(digest, previous)) {
			return fmt.Errorf("%s 已有本地修改，自动更新不会覆盖；请先另存该文件", f.Path)
		}
	}
	return nil
}
