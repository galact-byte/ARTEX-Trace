package selfupdate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The copied test program exercises the real helper protocol, never a product
// installation. The helper must run before Go's test flag parsing, as in main.
func TestMain(m *testing.M) {
	if handled, code := RunHelper(); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

const lifecycleEnv = "ARTEX_UPDATE_LIFECYCLE_TEST"

func TestAutomaticUpdateHelperLifecycle(t *testing.T) {
	for _, mode := range []string{"ready", "failed-start"} {
		t.Run(mode, func(t *testing.T) {
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			directory := t.TempDir()
			binary := "artex"
			if filepath.Ext(executable) == ".exe" {
				binary += ".exe"
			}
			target := filepath.Join(directory, binary)
			if err := copyCandidate(executable, target); err != nil {
				t.Fatal(err)
			}
			logFile, err := os.Create(filepath.Join(directory, "test-processes.log"))
			if err != nil {
				t.Fatal(err)
			}
			defer logFile.Close()
			command := exec.CommandContext(t.Context(), target, "-test.run=^TestAutomaticUpdateLifecycleChild$", "-test.timeout=90s")
			command.Env = append(os.Environ(), lifecycleEnv+"="+mode)
			command.Stdout = logFile
			command.Stderr = logFile
			if err := command.Run(); err != nil {
				t.Fatalf("old process shutdown: %v", err)
			}
			report := filepath.Join(directory, "lifecycle-result")
			deadline := time.Now().Add(30 * time.Second)
			for {
				data, err := os.ReadFile(report)
				if err == nil {
					want := "updated"
					if mode == "failed-start" {
						want = "recovered"
					}
					if string(data) != want {
						t.Fatalf("result=%q, want %q", data, want)
					}
					break
				}
				if time.Now().After(deadline) {
					data, _ := os.ReadFile(filepath.Join(directory, "test-processes.log"))
					t.Fatalf("helper did not finish: %v\n%s", err, data)
				}
				time.Sleep(100 * time.Millisecond)
			}
			for name, want := range map[string]string{"config.json": "user configuration", "data/keep.txt": "user evidence"} {
				data, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(name)))
				if err != nil || string(data) != want {
					t.Fatalf("user file changed: %s: %q (%v)", name, data, err)
				}
			}
			// Let the monitoring helper observe the final marker removal before cleanup.
			time.Sleep(500 * time.Millisecond)
		})
	}
}

func TestAutomaticUpdateLifecycleChild(t *testing.T) {
	mode := os.Getenv(lifecycleEnv)
	if mode == "" {
		t.Skip("isolated subprocess only")
	}
	p, err := ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(p.Dir, "lifecycle-result")
	if m, ok := readMarker(p.Marker); ok {
		directory, err := bundleDirectory(p, m)
		if err != nil {
			t.Fatal(err)
		}
		journal, err := loadJournal(directory)
		if err != nil || journal.State != "pending" {
			t.Fatalf("new program started before installation: %+v (%v)", journal, err)
		}
		if mode == "failed-start" {
			os.Exit(1)
		}
		Settle()
		if _, err := os.Stat(p.Marker); !os.IsNotExist(err) {
			t.Fatalf("ready program did not settle: %v", err)
		}
		if err := os.WriteFile(report, []byte("updated"), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if _, err := os.Stat(filepath.Join(p.Dir, "attempted")); err == nil {
		if _, err := os.Stat(filepath.Join(p.Dir, "update-manifest.json")); !os.IsNotExist(err) {
			t.Fatalf("failed update resources not restored: %v", err)
		}
		if err := os.WriteFile(report, []byte("recovered"), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	for name, body := range map[string]string{"config.json": "user configuration", "data/keep.txt": "user evidence", "attempted": "1"} {
		filename := filepath.Join(p.Dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	original, err := os.ReadFile(p.Current)
	if err != nil {
		t.Fatal(err)
	}
	payload, name := automaticUpdateWebFixture(t, original)
	digest := sha256.Sum256(payload)
	base := "https://github.com/" + Repo + "/releases/download/v0.5.3/"
	release := &Release{TagName: "v0.5.3", Assets: []Asset{{Name: name, URL: base + name, Size: int64(len(payload))}, {Name: sumsAsset, URL: base + sumsAsset}}}
	client := NewClient("")
	client.Transport = publicReleaseTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.String() {
		case base + sumsAsset:
			return publicReleaseResponse(request, http.StatusOK, hex.EncodeToString(digest[:])+"  "+name+"\n"), nil
		case base + name:
			response := publicReleaseResponse(request, http.StatusOK, "")
			response.Body = io.NopCloser(bytes.NewReader(payload))
			return response, nil
		default:
			return nil, fmt.Errorf("unexpected release request: %s", request.URL)
		}
	})
	if err := Stage(t.Context(), client, release, "v0.5.2", nil); err != nil {
		t.Fatal(err)
	}
	current, err := os.ReadFile(p.Current)
	if err != nil || !bytes.Equal(current, original) {
		t.Fatalf("download changed live program: %v", err)
	}
	if err := RestartAfterShutdown(); err != nil {
		t.Fatal(err)
	}
}
