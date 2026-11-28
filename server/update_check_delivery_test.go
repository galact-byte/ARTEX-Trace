package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"testing"

	"github.com/Autumn-27/artex/selfupdate"
)

func checkReleaseForTest(t *testing.T, current, delivery string, release *selfupdate.Release, fetchErr error) map[string]any {
	t.Helper()
	oldCache, oldVersion := relCache, BuildVersion
	t.Cleanup(func() { relCache, BuildVersion = oldCache, oldVersion })
	BuildVersion = current
	calls := 0
	relCache = newTestCache(func(context.Context, *http.Client) (*selfupdate.Release, error) {
		calls++
		return release, fetchErr
	})
	s := &Server{m: &Manager{}}
	if delivery == "desktop" {
		s.desktopSession = &desktopSession{}
	}
	response := httptest.NewRecorder()
	s.updateCheck(response, httptest.NewRequest(http.MethodGet, "/api/update/check?force=1", nil))
	if response.Code != http.StatusOK || calls != 1 {
		t.Fatalf("status=%d, metadata requests=%d, body=%s", response.Code, calls, response.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestUpdateCheckSelectsCurrentDeliveryWithoutStaging(t *testing.T) {
	for _, delivery := range []string{"desktop", "web"} {
		t.Run(delivery, func(t *testing.T) {
			ext := ".zip"
			if runtime.GOOS == "linux" && delivery == "desktop" {
				ext = ".AppImage"
			} else if runtime.GOOS != "windows" && delivery == "web" {
				ext = ".tar.gz"
			}
			name := "artex-v0.5.1-" + delivery + "-" + runtime.GOOS + "-" + runtime.GOARCH + ext
			url := "https://github.com/" + selfupdate.Repo + "/releases/download/v0.5.1/" + name
			rel := &selfupdate.Release{TagName: "v0.5.1", Body: "Release notes", Assets: []selfupdate.Asset{{Name: name, URL: url, Size: 123}}}
			got := checkReleaseForTest(t, "v0.5.0", delivery, rel, nil)
			if got["delivery"] != delivery || got["has_update"] != true || got["download_url"] != url || got["asset"] != name || got["asset_available"] != true {
				t.Fatalf("unexpected check result: %+v", got)
			}
			if got["notes"] != rel.Body || got["updatable"] != false || got["apply_supported"] != false || got["error"] != nil {
				t.Fatalf("check must expose notes without probing write permissions or staging: %+v", got)
			}
		})
	}
}

func TestUpdateCheckMissingPackageStillReportsNewVersion(t *testing.T) {
	rel := &selfupdate.Release{TagName: "v0.5.1", Assets: []selfupdate.Asset{{Name: "artex-v0.5.1-windows-amd64.zip"}}}
	got := checkReleaseForTest(t, "v0.5.0", "desktop", rel, nil)
	if got["has_update"] != true || got["asset_available"] != false || got["download_url"] != nil || got["html_url"] != "https://github.com/"+selfupdate.Repo+"/releases/tag/v0.5.1" {
		t.Fatalf("missing package must not hide the release or invent a download: %+v", got)
	}
}

func TestUpdateCheckHandlesCurrentNewerAndDevelopmentVersions(t *testing.T) {
	for _, tc := range []struct {
		current    string
		comparable bool
	}{
		{"v0.5.1", true}, {"v0.5.2", true}, {"dev", false}, {"v0.5.1-2-g1234567", false},
	} {
		t.Run(tc.current, func(t *testing.T) {
			got := checkReleaseForTest(t, tc.current, "web", &selfupdate.Release{TagName: "v0.5.1"}, nil)
			if got["has_update"] != false || got["comparable"] != tc.comparable {
				t.Fatalf("unexpected version comparison: %+v", got)
			}
		})
	}
}

func TestUpdateWriteEndpointsAreDisabled(t *testing.T) {
	paths, err := selfupdate.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{paths.New, paths.Sum, paths.Old, paths.Marker} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("update endpoint test requires an isolated test executable: %s (%v)", path, err)
		}
	}

	oldCache := relCache
	t.Cleanup(func() { relCache = oldCache })
	fetches := 0
	relCache = newTestCache(func(context.Context, *http.Client) (*selfupdate.Release, error) {
		fetches++
		return nil, errors.New("unexpected release lookup from a disabled write endpoint")
	})
	s := &Server{m: &Manager{}}
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"apply", s.updateApply},
		{"rollback", s.updateRollback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			tc.handler(response, httptest.NewRequest(http.MethodPost, "/api/update/"+tc.name, nil))
			if response.Code != http.StatusGone {
				t.Errorf("write endpoint status = %d, want %d; body: %s", response.Code, http.StatusGone, response.Body.String())
			}
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Error == "" {
				t.Errorf("disabled write endpoint must explain manual upgrades: %s (%v)", response.Body.String(), err)
			}
		})
	}
	if fetches != 0 {
		t.Errorf("disabled write endpoints performed %d release lookups", fetches)
	}
	for _, path := range []string{paths.New, paths.Sum, paths.Old, paths.Marker} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("write endpoint changed update state: %s (%v)", path, err)
		}
	}
	select {
	case <-RestartRequested():
		t.Error("disabled write endpoint requested a process restart")
	default:
	}
}

func TestUpdateCheckFailureKeepsReleasePageAvailable(t *testing.T) {
	got := checkReleaseForTest(t, "v0.5.0", "web", nil, errors.New("release API unavailable"))
	if got["error"] != "release API unavailable" || got["html_url"] != "https://github.com/"+selfupdate.Repo+"/releases" || got["has_update"] != false || got["download_url"] != nil {
		t.Fatalf("failed check must retain a safe release-page fallback: %+v", got)
	}
}
