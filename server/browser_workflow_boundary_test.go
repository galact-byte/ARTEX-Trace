package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func TestBrowserWorkflowFailedAPIRequestHasIncompleteEvidence(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer site.Close()
	input := fmt.Sprintf(`{"base_url":%q,"timeout_ms":500,"identities":[{"name":"broken","steps":[{"action":"request","url":"/lost"}]}]}`, site.URL)
	res, err := browserWorkflowUnderTest(t).Call(context.Background(), json.RawMessage(input), &actool.ToolContext{WorkingDir: t.TempDir()})
	if err != nil || res.IsError {
		t.Fatalf("transport: %v %s", err, res.Flatten())
	}
	if !strings.Contains(res.Flatten(), `"capture_complete":false`) || !strings.Contains(res.Flatten(), `"url":"`+site.URL+`/lost"`) {
		t.Fatalf("failed API request falsely has complete/empty evidence: %s", res.Flatten())
	}
}

func TestBrowserWorkflowStopsAtDeadlineAndBlocksCrossOriginRedirect(t *testing.T) {
	tool := browserWorkflowUnderTest(t)
	t.Run("deadline", func(t *testing.T) {
		site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `<html><body>ready</body></html>`) }))
		defer site.Close()
		input := fmt.Sprintf(`{"base_url":%q,"run_timeout_ms":1000,"identities":[{"name":"waits","steps":[{"action":"goto","url":"/"},{"action":"click","selector":"#missing"}]},{"name":"must-not-start","steps":[{"action":"goto","url":"/"}]}]}`, site.URL)
		res, err := tool.Call(context.Background(), json.RawMessage(input), &actool.ToolContext{WorkingDir: t.TempDir()})
		if err != nil || !strings.Contains(res.Flatten(), `"timed_out":true`) || !strings.Contains(res.Flatten(), `"name":"must-not-start","status":"not_run"`) {
			t.Fatalf("run deadline ignored: %v %s", err, res.Flatten())
		}
	})
	t.Run("cross-origin redirect", func(t *testing.T) {
		var visited atomic.Int32
		other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { visited.Add(1) }))
		defer other.Close()
		site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 302) }))
		defer site.Close()
		input := fmt.Sprintf(`{"base_url":%q,"identities":[{"name":"scope","steps":[{"action":"goto","url":"/"}]}]}`, site.URL)
		res, err := tool.Call(context.Background(), json.RawMessage(input), &actool.ToolContext{WorkingDir: t.TempDir()})
		if err != nil || visited.Load() != 0 || !strings.Contains(res.Flatten(), `"blocked_requests":1`) || !strings.Contains(res.Flatten(), `"status":"failed"`) {
			t.Fatalf("redirect escaped scope: visits=%d error=%v result=%s", visited.Load(), err, res.Flatten())
		}
	})
}
