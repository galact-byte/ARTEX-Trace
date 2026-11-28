package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

const automaticUpdateStageChildEnv = "ARTEX_AUTOMATIC_UPDATE_STAGE_TEST"

func TestAutomaticUpdateStagesPublishedWebPackage(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "artex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	copyPath := filepath.Join(t.TempDir(), name)
	source, err := os.Open(executable)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	destination, err := os.OpenFile(copyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(destination, source)
	closeErr := destination.Close()
	if copyErr != nil || closeErr != nil {
		t.Fatalf("copy isolated test executable: %v; close: %v", copyErr, closeErr)
	}
	command := exec.CommandContext(t.Context(), copyPath, "-test.run=^TestAutomaticUpdateStageChild$", "-test.timeout=90s", "-test.v")
	command.Env = append(os.Environ(), automaticUpdateStageChildEnv+"=1")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("isolated published-package staging failed: %v\n%s", err, output)
	}
}

func TestAutomaticUpdateStageChild(t *testing.T) {
	if os.Getenv(automaticUpdateStageChildEnv) != "1" {
		t.Skip("executed only in a copied test executable inside the parent test's temporary directory")
	}
	paths, err := ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(paths.Current)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"config.json": "user configuration", "data/keep.txt": "user task evidence"} {
		path := filepath.Join(paths.Dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	payload, name := automaticUpdateWebFixture(t, original)
	digest := sha256.Sum256(payload)
	url := "https://github.com/" + Repo + "/releases/download/v0.5.3/"
	legacyName := AssetName("v0.5.3", runtime.GOOS, runtime.GOARCH)
	release := &Release{TagName: "v0.5.3", Assets: []Asset{
		{Name: name, URL: url + name, Size: int64(len(payload))},
		{Name: legacyName, URL: url + legacyName, Size: int64(len(payload))},
		{Name: sumsAsset, URL: url + sumsAsset},
	}}
	client := NewClient("")
	requests := 0
	client.Transport = publicReleaseTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case url + sumsAsset:
			return publicReleaseResponse(req, http.StatusOK, hex.EncodeToString(digest[:])+"  "+name+"\n"+hex.EncodeToString(digest[:])+"  "+legacyName+"\n"), nil
		case url + name:
			requests++
			response := publicReleaseResponse(req, http.StatusOK, "")
			response.Body = io.NopCloser(bytes.NewReader(payload))
			return response, nil
		default:
			return nil, fmt.Errorf("unexpected release request (legacy combined package must not be selected): %s", req.URL)
		}
	})
	if err := Stage(t.Context(), client, release, "v0.5.2", nil); err != nil {
		t.Fatalf("published web %s package should stage successfully: %v", runtime.GOOS, err)
	}
	if requests != 1 {
		t.Fatalf("modern delivery package downloads=%d, want exactly one", requests)
	}
	staged, err := os.ReadFile(paths.New)
	if err != nil || !bytes.Equal(staged, original) {
		t.Fatalf("staged executable does not match the verified package: %v", err)
	}
	current, err := os.ReadFile(paths.Current)
	if err != nil || !bytes.Equal(current, original) {
		t.Fatalf("staging replaced the running executable before safe shutdown: %v", err)
	}
	for name, want := range map[string]string{"config.json": "user configuration", "data/keep.txt": "user task evidence"} {
		body, err := os.ReadFile(filepath.Join(paths.Dir, filepath.FromSlash(name)))
		if err != nil || string(body) != want {
			t.Fatalf("staging changed user-owned %s: %v", name, err)
		}
	}
	if _, ok := readMarker(paths.Marker); !ok {
		t.Fatal("a successful stage must persist recovery state before promising readiness")
	}
}

func automaticUpdateWebFixture(t *testing.T, executable []byte) ([]byte, string) {
	t.Helper()
	root := "artex-v0.5.3-web-" + runtime.GOOS + "-" + runtime.GOARCH
	binary := "artex"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	digest := sha256.Sum256(executable)
	manifest, err := json.Marshal(map[string]any{
		"format": 1, "version": "v0.5.3", "delivery": "web", "os": runtime.GOOS, "arch": runtime.GOARCH, "schema_epoch": 1, "runtime_epoch": 1,
		"files": []map[string]any{{"path": binary, "sha256": hex.EncodeToString(digest[:]), "size": len(executable)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	entries := []struct {
		name string
		body []byte
	}{{binary, executable}, {"update-manifest.json", manifest}}
	var buffer bytes.Buffer
	if runtime.GOOS == "windows" {
		writer := zip.NewWriter(&buffer)
		for _, entry := range entries {
			header := &zip.FileHeader{Name: root + "/" + entry.name, Method: zip.Deflate}
			header.SetMode(0755)
			member, err := writer.CreateHeader(header)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := member.Write(entry.body); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return buffer.Bytes(), root + ".zip"
	}
	compressed := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(compressed)
	for _, entry := range entries {
		if err := writer.WriteHeader(&tar.Header{Name: root + "/" + entry.name, Mode: 0755, Size: int64(len(entry.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(entry.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes(), root + ".tar.gz"
}
