package miniappcapture

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMiniappAPIStructuredAndFailureDoesNotLeakBody(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/configs":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"mode":"rule"}`))
		case "/secret":
			w.WriteHeader(403)
			_, _ = w.Write([]byte("private token must not appear"))
		case "/large":
			_, _ = w.Write([]byte(strings.Repeat("x", 4*1024*1024+1)))
		}
	}))
	defer s.Close()
	c := &Client{http: s.Client(), base: s.URL}
	var raw json.RawMessage
	if err := c.Call(context.Background(), "GET", "/configs", nil, &raw); err != nil || !strings.Contains(string(raw), "rule") {
		t.Fatalf("structured read failed: %v %s", err, raw)
	}
	if err := c.Call(context.Background(), "GET", "/secret", nil, nil); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("error missing or leaked body: %v", err)
	}
	if err := c.Call(context.Background(), "GET", "/large", nil, &raw); err == nil {
		t.Fatal("oversize config accepted")
	}
}
func TestMiniappAPIConfigReloadUsesCallerDeadline(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3200 * time.Millisecond)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer s.Close()
	c := NewClient("unused-test-pipe")
	c.base = s.URL
	c.http.Transport.(*http.Transport).DialContext = (&net.Dialer{}).DialContext
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := c.Call(ctx, "PUT", "/configs?force=true", map[string]string{"payload": "mode: rule"}, nil); err != nil {
		t.Fatalf("config reload rejected before caller deadline: %v", err)
	}
}

func TestMiniappAPICancellation(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer s.Close()
	c := &Client{http: s.Client(), base: s.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := c.Call(ctx, "GET", "/configs", nil, nil); err == nil {
		t.Fatal("cancelled read accepted")
	}
}
