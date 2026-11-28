package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareResourcesRetainsUserSkills(t *testing.T) {
	resources, base := t.TempDir(), t.TempDir()
	source := filepath.Join(resources, "skills", "example")
	if err := os.MkdirAll(source, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), []byte("bundled"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := PrepareResources(base, resources); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(base, "skills", "example", "SKILL.md")
	if data, err := os.ReadFile(destination); err != nil || string(data) != "bundled" {
		t.Fatalf("bundled skill: %q %v", data, err)
	}
	if err := os.WriteFile(destination, []byte("user edited"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := PrepareResources(base, resources); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(destination); err != nil || string(data) != "user edited" {
		t.Fatalf("user skill overwritten: %q %v", data, err)
	}
}

func TestPrepareResourcesMissingBundleDoesNotLeavePartialCopy(t *testing.T) {
	base, resources := t.TempDir(), t.TempDir()
	if err := PrepareResources(base, resources); err == nil {
		t.Fatal("missing bundled skills accepted")
	}
	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial copy left behind: %v %v", entries, err)
	}
}

func TestPrepareResourcesPortableDirectoryIsUnchanged(t *testing.T) {
	base := t.TempDir()
	if err := PrepareResources(base, base); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 0 {
		t.Fatalf("portable directory changed: %v %v", entries, err)
	}
}
