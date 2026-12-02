package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestFindingsListReportsDatabaseFailure(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	defer m.Close()
	s := &Server{m: m}
	if err := m.pg.Close(); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		"/api/exploration/findings",
		"/api/exploration/findings?page=1&limit=20",
	} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.findings(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("database failure status=%d want 500; body=%s", rec.Code, rec.Body.String())
			}
			var payload struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || strings.TrimSpace(payload.Error) == "" {
				t.Fatalf("expected JSON error, got %s (decode error: %v)", rec.Body.String(), err)
			}
		})
	}
}

func TestFindingsListPreservesSuccessfulArrayResponses(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	defer m.Close()
	// Keep the empty-list fixture independent of findings left by other tests.
	// The temporary table belongs only to this pool's single connection.
	m.pg.SetMaxOpenConns(1)
	if _, err := m.pg.Exec(`CREATE TEMP TABLE findings (LIKE findings INCLUDING DEFAULTS)`); err != nil {
		t.Fatal(err)
	}
	s := &Server{m: m}

	t.Run("empty", func(t *testing.T) {
		rec := httptest.NewRecorder()
		s.findings(rec, httptest.NewRequest(http.MethodGet, "/api/exploration/findings", nil))
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
			t.Fatalf("empty list status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("populated", func(t *testing.T) {
		id, err := m.pg.AddFinding(0, 0, "IDOR", "List fixture", db.SeverityHigh, "local proof", "request/response", "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		s.findings(rec, httptest.NewRequest(http.MethodGet, "/api/exploration/findings", nil))
		var items []FindingDTO
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &items) != nil || len(items) != 1 {
			t.Fatalf("populated list status=%d body=%s", rec.Code, rec.Body.String())
		}
		item := items[0]
		if item.FindingID != strconv.FormatInt(id, 10) || item.VulnClass != "IDOR" ||
			item.Name != "List fixture" || item.Severity != db.SeverityHigh ||
			item.Summary != "local proof" || item.Evidence != "request/response" {
			t.Fatalf("unexpected finding: %+v", item)
		}
	})
}
