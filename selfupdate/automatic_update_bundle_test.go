package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func automaticBundleFixture(t *testing.T) (Paths, string, bundleJournal) {
	t.Helper()
	root := t.TempDir()
	binary := "artex"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	p := Paths{Dir: root, Current: filepath.Join(root, binary), Marker: filepath.Join(root, "artex.upgrade.json")}
	dir := filepath.Join(root, ".artex-update-test")
	j := bundleJournal{State: "staged", Manifest: packageManifest{Format: 1, Version: "v0.5.3", Delivery: "web", OS: runtime.GOOS, Arch: runtime.GOARCH, SchemaEpoch: SchemaEpoch, RuntimeEpoch: RuntimeEpoch}}
	for name, body := range map[string]string{binary: "new program", "skills/builtin/SKILL.md": "new skill"} {
		filename := filepath.Join(dir, "new", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256([]byte(body))
		j.Manifest.Files = append(j.Manifest.Files, packageFile{Path: name, SHA256: hex.EncodeToString(digest[:]), Size: int64(len(body))})
	}
	if err := os.WriteFile(p.Current, []byte("old program"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"config.json": "user config", "data/portable-postgres/keep": "user database", "skills/custom/SKILL.md": "custom skill"} {
		filename := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return p, dir, j
}

func TestAutomaticUpdateBundleInstallAndRecoveryPreserveUserFiles(t *testing.T) {
	p, dir, j := automaticBundleFixture(t)
	if err := installBundle(p, dir, &j); err != nil {
		t.Fatal(err)
	}
	if j.State != "pending" {
		t.Fatalf("state=%s", j.State)
	}
	data, err := os.ReadFile(p.Current)
	if err != nil || string(data) != "new program" {
		t.Fatalf("program not replaced: %s (%v)", data, err)
	}
	if err := restoreBundle(p, dir, &j); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(p.Current)
	if err != nil || string(data) != "old program" {
		t.Fatalf("old program not recovered: %s (%v)", data, err)
	}
	if _, err := os.Stat(filepath.Join(p.Dir, "skills/builtin/SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("introduced file not removed on recovery: %v", err)
	}
	for name, want := range map[string]string{"config.json": "user config", "data/portable-postgres/keep": "user database", "skills/custom/SKILL.md": "custom skill"} {
		data, err := os.ReadFile(filepath.Join(p.Dir, filepath.FromSlash(name)))
		if err != nil || string(data) != want {
			t.Fatalf("user file %s changed: %s (%v)", name, data, err)
		}
	}
	if err := restoreBundle(p, dir, &j); err != nil {
		t.Fatalf("recovery must be idempotent: %v", err)
	}
}

func TestAutomaticUpdateBundleRefusesTamperedStagingBeforeReplacingAnyFile(t *testing.T) {
	p, dir, j := automaticBundleFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "new", filepath.Base(p.Current)), []byte("tampered"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := installBundle(p, dir, &j); err == nil {
		t.Fatal("tampered staged program accepted")
	}
	data, err := os.ReadFile(p.Current)
	if err != nil || string(data) != "old program" || len(j.Changes) != 0 {
		t.Fatalf("live installation changed before validation: %q %v", data, err)
	}
}

func TestAutomaticUpdateBundleRefusesCustomizedResources(t *testing.T) {
	p, dir, j := automaticBundleFixture(t)
	resource := filepath.Join(p.Dir, "skills/builtin/SKILL.md")
	if err := os.MkdirAll(filepath.Dir(resource), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resource, []byte("user edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := validateExistingFiles(p, j.Manifest); err == nil || !strings.Contains(err.Error(), "本地修改") {
		t.Fatalf("customized resource accepted: %v", err)
	}
	_ = dir
}

func TestAutomaticUpdateManifestContainsOnlyManagedProgramFiles(t *testing.T) {
	p, _, _ := automaticBundleFixture(t)
	if err := WritePackageManifest(p.Dir, "v0.5.3", "web", runtime.GOOS, runtime.GOARCH); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(p.Dir, "update-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest packageManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.SchemaEpoch != SchemaEpoch || manifest.RuntimeEpoch != RuntimeEpoch || manifest.Version != "v0.5.3" {
		t.Fatalf("wrong manifest identity: %+v", manifest)
	}
	seen := map[string]bool{}
	for _, file := range manifest.Files {
		if !managedPath(file.Path) || strings.HasPrefix(file.Path, "data/") {
			t.Fatalf("user data included: %s", file.Path)
		}
		seen[file.Path] = true
	}
	if !seen[filepath.Base(p.Current)] || seen["config.json"] {
		t.Fatalf("wrong managed files: %v", seen)
	}
}
