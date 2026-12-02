package androidruntime

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPortableAndroidToolResolution(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "tools", "android")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	name := "adb"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bundled := filepath.Join(bin, name)
	if err := os.WriteFile(bundled, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	executable := filepath.Join(root, "ARTEX-Trace.exe")
	got, err := lookPath("adb", executable)
	if err != nil || got != bundled {
		t.Fatalf("portable runtime must resolve without PATH changes: %q %v", got, err)
	}
	if _, err := lookPath("aapt2", executable); err == nil {
		t.Fatal("missing packaged program must not be ready")
	}
	if _, err := lookPath("../adb", executable); err == nil {
		t.Fatal("only Android executable names may resolve in portable directory")
	}
}

func TestAndroidToolKeepsExistingPATHPriority(t *testing.T) {
	root := t.TempDir()
	name := "adb"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	existing := filepath.Join(root, name)
	if err := os.WriteFile(existing, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	got, err := lookPath("adb", filepath.Join(t.TempDir(), "app.exe"))
	if err != nil || got != existing {
		t.Fatalf("existing configured tool must remain preferred: %q %v", got, err)
	}
}
