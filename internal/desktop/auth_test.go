package desktop

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/internal/backend"
)

func TestDesktopDoesNotExposePasswordSetup(t *testing.T) {
	dir := t.TempDir()
	run, err := Start(context.Background(), backend.Options{DataDir: filepath.Join(dir, "data"), KeyDir: dir, SkillDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close(context.Background())
	response, err := http.Get(run.URL + "/api/auth/status")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("desktop exposes password setup without a local session: status=%d", response.StatusCode)
	}
}

func TestDesktopSessionRefreshAndPortConflict(t *testing.T) {
	dir := t.TempDir()
	options := backend.Options{DataDir: filepath.Join(dir, "data"), KeyDir: dir, SkillDir: dir}
	start := func() *backend.Runtime {
		t.Helper()
		run, err := Start(context.Background(), options)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := run.Close(context.Background()); err != nil {
				t.Error(err)
			}
		})
		return run
	}
	token := func(run *backend.Runtime) string {
		t.Helper()
		u, err := url.Parse(run.LaunchURL)
		if err != nil {
			t.Fatal(err)
		}
		fragment, err := url.ParseQuery(u.Fragment)
		if err != nil {
			t.Fatal(err)
		}
		secret := fragment.Get("desktop_session")
		if len(secret) != 64 {
			t.Fatal("missing private launch session")
		}
		return secret
	}
	check := func(run *backend.Runtime, secret, path string, want int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, run.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("%s: status=%d want=%d", path, response.StatusCode, want)
		}
	}
	first := start()
	oldToken, origin := token(first), first.URL
	check(first, oldToken, "/api/tasks", http.StatusOK)
	check(first, oldToken, "/api/auth/status", http.StatusOK)
	if _, err := os.Stat(filepath.Join(dir, "jwt.key")); !os.IsNotExist(err) {
		t.Fatal("desktop created a password signing key")
	}
	if err := first.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	second := start()
	newToken := token(second)
	if newToken == oldToken {
		t.Fatal("reused a previous desktop session")
	}
	if second.URL != origin {
		t.Fatal("restart unexpectedly moved origin")
	}
	check(second, oldToken, "/api/tasks", http.StatusUnauthorized)
	check(second, newToken, "/api/tasks", http.StatusOK)
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, second.URL+"/api/logs/stream?token="+newToken, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Error("desktop SSE did not accept session")
	}
	cancel()
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if err := second.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	occupied, err := net.Listen("tcp", strings.TrimPrefix(origin, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	third := start()
	if third.URL == origin {
		t.Fatal("reused occupied port")
	}
	check(third, token(third), "/api/tasks", http.StatusOK)
	check(third, newToken, "/api/tasks", http.StatusUnauthorized)
	state, err := os.ReadFile(filepath.Join(options.DataDir, "desktop.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(state), newToken) || strings.Contains(string(state), token(third)) {
		t.Fatal("private session persisted to port preferences")
	}
}
