package selfupdate

import "testing"

func TestReleaseDownloadSelectsPublishedDeliveryAndPlatform(t *testing.T) {
	for _, tc := range []struct{ delivery, system, arch, extension string }{
		{"desktop", "windows", "amd64", ".zip"},
		{"desktop", "windows", "arm64", ".zip"},
		{"desktop", "darwin", "amd64", ".zip"},
		{"desktop", "darwin", "arm64", ".zip"},
		{"desktop", "linux", "amd64", ".deb"},
		{"desktop", "linux", "arm64", ".deb"},
		{"web", "windows", "amd64", ".zip"},
		{"web", "windows", "arm64", ".zip"},
		{"web", "darwin", "amd64", ".tar.gz"},
		{"web", "darwin", "arm64", ".tar.gz"},
		{"web", "linux", "amd64", ".tar.gz"},
		{"web", "linux", "arm64", ".tar.gz"},
	} {
		t.Run(tc.delivery+"/"+tc.system+"/"+tc.arch, func(t *testing.T) {
			name := "artex-v0.5.1-" + tc.delivery + "-" + tc.system + "-" + tc.arch + tc.extension
			asset := Asset{Name: name, Size: 123, URL: "https://github.com/" + Repo + "/releases/download/v0.5.1/" + name}
			rel := &Release{TagName: "v0.5.1", Assets: []Asset{{Name: "artex-v0.5.1-windows-amd64.zip"}, asset}}
			got, ok := ReleaseDownload(rel, tc.delivery, tc.system, tc.arch)
			if !ok || got != asset {
				t.Fatalf("ReleaseDownload = %+v, %v; want %+v", got, ok, asset)
			}
		})
	}
}

func TestReleaseDownloadDoesNotGuessOrCrossDeliveryBoundaries(t *testing.T) {
	name := "artex-v0.5.1-desktop-windows-amd64.zip"
	validURL := "https://github.com/" + Repo + "/releases/download/v0.5.1/" + name
	for _, tc := range []struct {
		name                   string
		rel                    *Release
		delivery, system, arch string
	}{
		{"no release", nil, "desktop", "windows", "amd64"},
		{"unpublished platform", &Release{TagName: "v0.5.1"}, "desktop", "linux", "arm64"},
		{"other delivery", &Release{TagName: "v0.5.1", Assets: []Asset{{Name: name, URL: validURL, Size: 123}}}, "web", "windows", "amd64"},
		{"unknown architecture", &Release{TagName: "v0.5.1"}, "web", "linux", "386"},
		{"unknown system", &Release{TagName: "v0.5.1"}, "web", "other", "amd64"},
		{"unknown delivery", &Release{TagName: "v0.5.1"}, "other", "windows", "amd64"},
		{"draft", &Release{TagName: "v0.5.1", Draft: true, Assets: []Asset{{Name: name, URL: validURL, Size: 123}}}, "desktop", "windows", "amd64"},
		{"prerelease", &Release{TagName: "v0.5.1", Prerelease: true, Assets: []Asset{{Name: name, URL: validURL, Size: 123}}}, "desktop", "windows", "amd64"},
		{"unsafe URL", &Release{TagName: "v0.5.1", Assets: []Asset{{Name: name, URL: "javascript:alert(1)", Size: 123}}}, "desktop", "windows", "amd64"},
		{"other repository", &Release{TagName: "v0.5.1", Assets: []Asset{{Name: name, URL: "https://github.com/other/repo/releases/download/v0.5.1/" + name, Size: 123}}}, "desktop", "windows", "amd64"},
		{"empty asset", &Release{TagName: "v0.5.1", Assets: []Asset{{Name: name, URL: validURL}}}, "desktop", "windows", "amd64"},
		{"legacy AppImage", &Release{TagName: "v0.5.1", Assets: []Asset{{Name: "artex-v0.5.1-desktop-linux-amd64.AppImage", Size: 123, URL: "https://github.com/" + Repo + "/releases/download/v0.5.1/artex-v0.5.1-desktop-linux-amd64.AppImage"}}}, "desktop", "linux", "amd64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if asset, ok := ReleaseDownload(tc.rel, tc.delivery, tc.system, tc.arch); ok || asset.URL != "" {
				t.Fatalf("unexpected download: %+v, %v", asset, ok)
			}
		})
	}
}
