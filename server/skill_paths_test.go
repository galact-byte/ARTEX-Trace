package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWalkSkillFilesUsesPortablePaths(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "参考")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "说明.md"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	paths, err := walkSkillFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(paths, "\n"); got != "参考/\n参考/说明.md" {
		t.Fatalf("nonportable API paths: %q", got)
	}
}
