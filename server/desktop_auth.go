package server

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type desktopSession struct {
	origin string
	host   string
	token  string
}

// NewDesktopChecked accepts only an ephemeral session on a loopback origin.
func NewDesktopChecked(ctx context.Context, m *Manager, skillDir, dataDir, keyDir, origin, token string) (*Server, error) {
	u, err := url.Parse(origin)
	secret, tokenErr := hex.DecodeString(token)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || tokenErr != nil || len(secret) != 32 {
		return nil, fmt.Errorf("invalid desktop session configuration")
	}
	return newChecked(ctx, m, skillDir, dataDir, keyDir, &desktopSession{origin: origin, host: u.Host, token: token})
}

func (d *desktopSession) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != d.host || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != d.origin) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			writeErr(w, http.StatusForbidden, "不允许从其他网站访问本地客户端")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (d *desktopSession) authorize(w http.ResponseWriter, r *http.Request, next http.Handler) {
	if r.URL.Path == "/api/health" {
		next.ServeHTTP(w, r)
		return
	}
	// Desktop sessions deliberately do not accept persisted Web login cookies.
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(d.token)) != 1 {
		writeErr(w, http.StatusUnauthorized, "本地会话无效，请重新打开客户端")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/auth/") {
		if r.URL.Path == "/api/auth/status" && r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{"mode": "desktop", "initialized": true})
		} else {
			http.NotFound(w, r)
		}
		return
	}
	next.ServeHTTP(w, r)
}
