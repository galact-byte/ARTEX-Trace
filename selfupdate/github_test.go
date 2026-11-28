package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

type publicReleaseTransport func(*http.Request) (*http.Response, error)

func (f publicReleaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func publicReleaseResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}
}

func TestPublicReleaseMetadataUsesProjectRepository(t *testing.T) {
	client := NewClient("")
	client.Transport = publicReleaseTransport(func(req *http.Request) (*http.Response, error) {
		if got, want := req.URL.String(), "https://api.github.com/repos/galact-byte/ARTEX-Trace/releases/latest"; got != want {
			t.Fatalf("release metadata URL = %q, want %q", got, want)
		}
		if req.Header.Get("Authorization") != "" {
			t.Fatal("public release metadata must not require credentials")
		}
		if req.Header.Get("Accept") != "application/vnd.github+json" {
			t.Fatal("release metadata must request JSON")
		}
		return publicReleaseResponse(req, http.StatusOK, `{"tag_name":"v0.5.1","assets":[]}`), nil
	})
	release, err := FetchLatest(t.Context(), client)
	if err != nil {
		t.Fatal(err)
	}
	if release.TagName != "v0.5.1" {
		t.Fatalf("release tag = %q", release.TagName)
	}
}

func TestPublicReleaseUsesPublishedAssetURLs(t *testing.T) {
	payload := "public release archive"
	digest := sha256.Sum256([]byte(payload))
	wantSum := hex.EncodeToString(digest[:])
	client := NewClient("")
	client.Transport = publicReleaseTransport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "" {
			t.Fatal("public release download must not send credentials")
		}
		switch req.URL.String() {
		case "https://api.github.com/repos/galact-byte/ARTEX-Trace/releases/latest":
			return publicReleaseResponse(req, http.StatusOK, fmt.Sprintf(`{"tag_name":"v0.5.1","assets":[
				{"name":"SHA256SUMS","url":"https://api.github.com/repos/galact-byte/ARTEX-Trace/releases/assets/1","browser_download_url":"https://github.com/galact-byte/ARTEX-Trace/releases/download/v0.5.1/SHA256SUMS"},
				{"name":"archive.zip","url":"https://api.github.com/repos/galact-byte/ARTEX-Trace/releases/assets/2","browser_download_url":"https://github.com/galact-byte/ARTEX-Trace/releases/download/v0.5.1/archive.zip","size":%d}
			]}`, len(payload))), nil
		case "https://github.com/galact-byte/ARTEX-Trace/releases/download/v0.5.1/SHA256SUMS":
			return publicReleaseResponse(req, http.StatusOK, wantSum+"  archive.zip\n"), nil
		case "https://github.com/galact-byte/ARTEX-Trace/releases/download/v0.5.1/archive.zip":
			return publicReleaseResponse(req, http.StatusOK, payload), nil
		default:
			t.Fatalf("unexpected release request: %s", req.URL)
			return nil, nil
		}
	})
	release, err := FetchLatest(t.Context(), client)
	if err != nil {
		t.Fatal(err)
	}
	sums, err := fetchSums(t.Context(), client, release)
	if err != nil {
		t.Fatal(err)
	}
	asset, ok := release.FindAsset("archive.zip")
	if !ok {
		t.Fatal("release archive missing")
	}
	destination := filepath.Join(t.TempDir(), "archive.zip")
	got, err := download(t.Context(), client, asset, destination, func(Phase, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if got != wantSum || sums[asset.Name] != wantSum || readAll(t, destination) != payload {
		t.Fatal("release checksum or archive content mismatch")
	}
}

func TestPublicReleaseErrorsDoNotRequestPrivateCredentials(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			client := &http.Client{Transport: publicReleaseTransport(func(req *http.Request) (*http.Response, error) {
				return publicReleaseResponse(req, status, "{}"), nil
			})}
			_, err := FetchLatest(t.Context(), client)
			if err == nil {
				t.Fatal("expected release API error")
			}
			for _, privateConfiguration := range []string{"ARTEX_UPDATE_", "Contents", "私有仓库"} {
				if strings.Contains(err.Error(), privateConfiguration) {
					t.Fatalf("public release error requests private configuration: %v", err)
				}
			}
		})
	}
}
