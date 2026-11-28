package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/Autumn-27/artex/selfupdate"
)

func TestAutomaticUpdateOffersInstallForPublishedDelivery(t *testing.T) {
	for _, delivery := range []string{"web", "desktop"} {
		t.Run(delivery, func(t *testing.T) {
			if delivery == "desktop" && runtime.GOOS != "windows" {
				t.Skip("this contract covers the Windows portable desktop; native desktop installers require separate lifecycle coverage")
			}
			if selfupdate.InDocker() {
				t.Skip("container image replacement requires a separately approved deployment control plane")
			}
			extension := ".zip"
			if delivery == "web" && runtime.GOOS != "windows" {
				extension = ".tar.gz"
			}
			name := "artex-v0.5.3-" + delivery + "-" + runtime.GOOS + "-" + runtime.GOARCH + extension
			release := &selfupdate.Release{TagName: "v0.5.3", Assets: []selfupdate.Asset{{
				Name: name,
				URL:  "https://github.com/" + selfupdate.Repo + "/releases/download/v0.5.3/" + name,
				Size: 123,
			}}}
			got := checkReleaseForTest(t, "v0.5.2", delivery, release, nil)
			if got["has_update"] != true || got["asset_available"] != true || got["apply_supported"] != true || got["updatable"] != true {
				t.Fatalf("a newer supported %s package must offer in-app installation, got %+v", delivery, got)
			}
		})
	}
}

func TestAutomaticUpdateRefusesNonUpgradeBeforeStaging(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current string
		latest  string
		status  int
	}{
		{name: "same-version", current: "v0.5.3", latest: "v0.5.3", status: http.StatusConflict},
		{name: "downgrade", current: "v0.5.4", latest: "v0.5.3", status: http.StatusConflict},
		{name: "development-build", current: "dev", latest: "v0.5.3", status: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldCache, oldVersion := relCache, BuildVersion
			t.Cleanup(func() { relCache, BuildVersion = oldCache, oldVersion })
			BuildVersion = tc.current
			relCache = newTestCache(func(context.Context, *http.Client) (*selfupdate.Release, error) {
				return &selfupdate.Release{TagName: tc.latest}, nil
			})
			s := &Server{m: &Manager{}, ctx: t.Context()}
			response := httptest.NewRecorder()
			s.updateApply(response, httptest.NewRequest(http.MethodPost, "/api/update/apply", nil))
			if response.Code != tc.status {
				t.Fatalf("status=%d, want %d; body=%s", response.Code, tc.status, response.Body.String())
			}
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Error == "" {
				t.Fatalf("rejected update must explain why: %s (%v)", response.Body.String(), err)
			}
			select {
			case <-RestartRequested():
				t.Fatal("a non-upgrade request must not request process restart")
			default:
			}
		})
	}
}
