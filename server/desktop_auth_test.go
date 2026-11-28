package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDesktopSessionBoundary(t *testing.T) {
	token := strings.Repeat("ab", 32)
	key := []byte(strings.Repeat("k", 32))
	oldJWT, err := signJWT(key)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{jwtKey: key, desktopSession: &desktopSession{origin: "http://127.0.0.1:8787", host: "127.0.0.1:8787", token: token}}
	h := s.desktopSession.protect(s.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })))
	for _, tc := range []struct {
		name, method, path, credential, origin, host, site string
		want                                               int
	}{
		{name: "local session", credential: token, want: 204},
		{name: "missing session", want: 401},
		{name: "wrong session", credential: strings.Repeat("cd", 32), want: 401},
		{name: "old Web password session", credential: oldJWT, want: 401},
		{name: "same origin", credential: token, origin: "http://127.0.0.1:8787", want: 204},
		{name: "other website", method: "POST", credential: token, origin: "https://example.com", want: 403},
		{name: "other local port", credential: token, origin: "http://127.0.0.1:9000", want: 403},
		{name: "opaque origin", credential: token, origin: "null", want: 403},
		{name: "DNS rebinding", credential: token, host: "attacker.example:8787", want: 403},
		{name: "cross site without origin", credential: token, site: "cross-site", want: 403},
		{name: "health", path: "/api/health", want: 204},
		{name: "authenticated status", path: "/api/auth/status", credential: token, want: 200},
		{name: "no setup", method: "POST", path: "/api/auth/init", credential: token, want: 404},
		{name: "no password login", method: "POST", path: "/api/auth/login", credential: token, want: 404},
		{name: "no password change", method: "POST", path: "/api/auth/change-password", credential: token, want: 404},
		{name: "SSE", path: "/api/logs/stream?token=" + token, want: 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method := tc.method
			if method == "" {
				method = "GET"
			}
			path := tc.path
			if path == "" {
				path = "/api/tasks"
			}
			r := httptest.NewRequest(method, "http://127.0.0.1:8787"+path, nil)
			if tc.credential != "" {
				r.Header.Set("Authorization", "Bearer "+tc.credential)
			}
			if tc.host != "" {
				r.Host = tc.host
			}
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Sec-Fetch-Site", tc.site)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status=%d want=%d", w.Code, tc.want)
			}
			if w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("desktop must not expose cross-origin access")
			}
		})
	}
}

func TestWebStillRequiresPasswordSession(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	token, err := signJWT(key)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{jwtKey: key}
	h := s.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		token string
		want  int
	}{{"", 401}, {strings.Repeat("ab", 32), 401}, {token, 204}} {
		r := httptest.NewRequest("GET", "http://example.com/api/tasks", nil)
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("status=%d want=%d", w.Code, tc.want)
		}
	}
}

func TestDesktopConfigurationRejectsNonLoopback(t *testing.T) {
	for _, origin := range []string{"http://0.0.0.0:8787", "http://localhost:8787", "https://example.com:8787", "http://127.0.0.1:8787/path", "http://127.0.0.1:8787?x=1"} {
		if _, err := NewDesktopChecked(context.Background(), nil, "", "", "", origin, strings.Repeat("ab", 32)); err == nil {
			t.Fatalf("accepted %s", origin)
		}
	}
}
