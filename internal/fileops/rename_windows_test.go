//go:build windows

package fileops

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestRenameWaitsForTransientWindowsHandle(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "source")
	dst := filepath.Join(root, "destination")
	if err := os.Mkdir(src, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(src, "proof.txt")
	if err := os.WriteFile(file, []byte("evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := syscall.UTF16PtrFromString(file)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { time.Sleep(60 * time.Millisecond); _ = syscall.CloseHandle(h); close(done) }()
	defer func() { <-done }()
	if err := Rename(src, dst); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dst, "proof.txt"))
	if err != nil || string(b) != "evidence" {
		t.Fatalf("proof lost: %s %v", b, err)
	}
}
