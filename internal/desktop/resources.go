package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// PrepareResources seeds writable skills without changing subsequent user edits.
func PrepareResources(base, resources string) error {
	if base == "" {
		return errors.New("无法确定客户端的用户数据目录")
	}
	if filepath.Clean(base) == filepath.Clean(resources) {
		return nil
	}
	destination := filepath.Join(base, "skills")
	if info, err := os.Stat(destination); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("技能目录不是文件夹：%s", destination)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	source := filepath.Join(resources, "skills")
	if info, err := os.Stat(source); err != nil || !info.IsDir() {
		return fmt.Errorf("客户端缺少随包技能目录：%s", source)
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(base, ".skills-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := os.CopyFS(stage, os.DirFS(source)); err != nil {
		return err
	}
	if err := os.Rename(stage, destination); err != nil {
		return fmt.Errorf("初始化客户端技能目录：%w", err)
	}
	return nil
}
