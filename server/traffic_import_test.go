package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/traffic"
)

func importAPIFixture(t *testing.T, response []byte) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"time_ms": int64(1795774800123), "host": "evidence.local", "port": 443, "tls": true, "request": []byte("GET /import HTTP/1.1\r\nHost: evidence.local\r\n\r\n"), "response": response})
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func TestTrafficCaptureImportAPIAuthenticationCountsAndSource(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	body := importAPIFixture(t, nil) + importAPIFixture(t, []byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok"))
	r := httptest.NewRequest(http.MethodPost, "/api/traffic/import", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated upload: %d %s", w.Code, w.Body)
	}
	w = request("POST", "/api/traffic/import", body)
	if w.Code != 200 {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	var got traffic.CaptureImportResult
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Records != 2 || got.Imported != 1 || got.Incomplete != 1 || len(got.TrafficIDs) != 1 {
		t.Fatalf("counts: %+v", got)
	}
	w = request("POST", "/api/traffic/import", body)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Imported != 0 || got.Existing != 1 {
		t.Fatalf("duplicate: %+v", got)
	}
	w = request("GET", "/api/traffic?host=evidence.local", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"count":1`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	w = request("GET", "/api/traffic/exchange?id="+got.TrafficIDs[0], "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"capture_source"`) || !strings.Contains(w.Body.String(), got.SourceSHA256) || !strings.Contains(w.Body.String(), `"record":2`) {
		t.Fatalf("source: %d %s", w.Code, w.Body)
	}
}

func TestTrafficCaptureImportAPIRejectsInvalidLargeDisabledAndClosed(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	for _, body := range []string{"", "null", "broken json", importAPIFixture(t, nil)} {
		w := request("POST", "/api/traffic/import", body)
		if w.Code != 400 {
			t.Fatalf("invalid input: %d %s", w.Code, w.Body)
		}
	}
	w := request("POST", "/api/traffic/import", strings.Repeat(" ", traffic.MaxCaptureImportBytes+1))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize: %d %s", w.Code, w.Body)
	}
	tr := s.m.traffic
	s.m.traffic = nil
	w = request("POST", "/api/traffic/import", "{}")
	s.m.traffic = tr
	if w.Code != 404 {
		t.Fatalf("disabled: %d %s", w.Code, w.Body)
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	w = request("POST", "/api/traffic/import", importAPIFixture(t, []byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")))
	if w.Code != 500 {
		t.Fatalf("closed: %d %s", w.Code, w.Body)
	}
}
