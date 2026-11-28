//go:build windows

package portablepg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestJunctionTargetWithDirectoryReader(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "entry")
	if err := os.Mkdir(link, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "original")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "sentinel"), []byte("original data"), 0600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(reader)
	if err := setJunctionTarget(link, target); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(link, "sentinel"))
	if err != nil || string(data) != "original data" {
		t.Fatalf("directory entry cannot access original data: %q, %v", data, err)
	}
}

func TestPostgresPathCleanupPreservesData(t *testing.T) {
	root := filepath.Join(t.TempDir(), "中文 😀 directory")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	mapped, cleanup, err := postgresPath(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cleanup() })
	for _, r := range mapped {
		if r > 127 {
			t.Fatalf("PostgreSQL path is not ASCII: %q", mapped)
		}
	}
	if err := os.WriteFile(filepath.Join(mapped, "sentinel"), []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Dir(mapped)); !os.IsNotExist(err) {
		t.Fatalf("temporary entry remains: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "sentinel"))
	if err != nil || string(data) != "retained" {
		t.Fatalf("cleanup changed original data: %q, %v", data, err)
	}
}

func TestPortableDatabaseFailedStartCleansPaths(t *testing.T) {
	parent := t.TempDir()
	bin := filepath.Join(parent, "中文 😀 bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"initdb.exe", "pg_ctl.exe", "postgres.exe"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("invalid executable"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(parent, "中文 😀 data")
	for range 2 {
		_, err := Start(t.Context(), bin, root)
		if err == nil || strings.Contains(err.Error(), "已有客户端") {
			t.Fatalf("failed start did not release ownership: %v", err)
		}
		entries, err := os.ReadDir(parent)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".artex-pg-") {
				t.Fatalf("failed start left temporary entry: %s", entry.Name())
			}
		}
	}
}
