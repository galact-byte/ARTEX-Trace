package selfupdate

import (
	"archive/zip"
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAutomaticUpdateRejectsConflictingChecksums(t *testing.T) {
	name := "artex-v0.5.3-web-windows-amd64.zip"
	body := strings.Repeat("a", 64) + "  " + name + "\n" + strings.Repeat("b", 64) + "  " + name + "\n"
	client, release := automaticUpdateSumsFixture(body)
	if _, err := fetchSums(t.Context(), client, release); err == nil {
		t.Fatal("conflicting hashes for the same release attachment must be rejected")
	}
}

func TestAutomaticUpdateRejectsTruncatedChecksumManifest(t *testing.T) {
	body := strings.Repeat("a", 64) + "  archive.zip\n" + strings.Repeat("#", 1<<20)
	client, release := automaticUpdateSumsFixture(body)
	if _, err := fetchSums(t.Context(), client, release); err == nil {
		t.Fatal("an oversized checksum manifest must fail, not silently accept its truncated prefix")
	}
}

func automaticUpdateSumsFixture(body string) (*http.Client, *Release) {
	asset := Asset{
		Name: "SHA256SUMS",
		URL:  "https://github.com/" + Repo + "/releases/download/v0.5.3/SHA256SUMS",
		Size: int64(len(body)),
	}
	client := NewClient("")
	client.Transport = publicReleaseTransport(func(req *http.Request) (*http.Response, error) {
		return publicReleaseResponse(req, http.StatusOK, body), nil
	})
	return client, &Release{TagName: "v0.5.3", Assets: []Asset{asset}}
}

func TestAutomaticUpdateRejectsAmbiguousExecutables(t *testing.T) {
	name := "artex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	archive := automaticUpdateZIP(t, []automaticUpdateZIPEntry{
		{name: "release/" + name, mode: 0755, contents: "candidate one"},
		{name: "other/" + name, mode: 0755, contents: "candidate two"},
	})
	destination := filepath.Join(t.TempDir(), "candidate")
	if err := extractBinary(archive, destination); err == nil {
		t.Error("multiple executable candidates must be rejected rather than selecting the first")
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Errorf("a rejected archive must not leave an installable candidate: %v", err)
	}
}

func TestAutomaticUpdateRejectsSymlinkExecutable(t *testing.T) {
	name := "artex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	archive := automaticUpdateZIP(t, []automaticUpdateZIPEntry{
		{name: "release/" + name, mode: os.ModeSymlink | 0777, contents: "../../unrelated-program"},
	})
	destination := filepath.Join(t.TempDir(), "candidate")
	if err := extractBinary(archive, destination); err == nil {
		t.Error("an executable candidate must be a regular archive member, not a symbolic link")
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Errorf("a rejected archive must not leave an installable candidate: %v", err)
	}
}

type automaticUpdateZIPEntry struct {
	name     string
	mode     os.FileMode
	contents string
}

func automaticUpdateZIP(t *testing.T, entries []automaticUpdateZIPEntry) string {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		header.SetMode(entry.mode)
		member, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write([]byte(entry.contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "release.zip")
	if err := os.WriteFile(path, buffer.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
