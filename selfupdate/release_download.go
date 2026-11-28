package selfupdate

import "net/url"

// ReleaseDownload only offers an attachment actually published for this delivery
// and host. It must never fall back to the legacy combined executable package.
func ReleaseDownload(rel *Release, delivery, goos, goarch string) (Asset, bool) {
	if rel == nil || rel.Draft || rel.Prerelease || (delivery != "desktop" && delivery != "web") || (goarch != "amd64" && goarch != "arm64") {
		return Asset{}, false
	}
	extension := ".zip"
	switch goos {
	case "windows":
	case "darwin":
		if delivery == "web" {
			extension = ".tar.gz"
		}
	case "linux":
		extension = ".tar.gz"
		if delivery == "desktop" {
			extension = ".AppImage"
		}
	default:
		return Asset{}, false
	}
	name := "artex-" + rel.TagName + "-" + delivery + "-" + goos + "-" + goarch + extension
	asset, ok := rel.FindAsset(name)
	expectedURL := "https://github.com/" + Repo + "/releases/download/" + url.PathEscape(rel.TagName) + "/" + url.PathEscape(name)
	if !ok || asset.Size <= 0 || asset.URL != expectedURL {
		return Asset{}, false
	}
	return asset, true
}
