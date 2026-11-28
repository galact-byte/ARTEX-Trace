package traffic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func captureFixture(t *testing.T, request, response []byte) []byte {
	t.Helper()
	v := map[string]any{"time_ms": int64(1795774800123), "host": "evidence.local", "port": 443, "tls": true, "request": request, "response": response}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

func captureStore(t *testing.T) *Traffic {
	t.Helper()
	tr, err := Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	return tr
}

func TestCaptureImportPreservesWireBytesSourceAndDuplicateCounts(t *testing.T) {
	tr := captureStore(t)
	req := []byte("POST /home?a=1 HTTP/1.1\r\nHost: evidence.local\r\nContent-Type: application/octet-stream\r\nContent-Length: 4\r\n\r\n\x00\xff\r\n")
	resp := []byte("HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\nContent-Length: 4\r\n\r\n\x01\xfe\r\n")
	input := append(captureFixture(t, req, nil), captureFixture(t, req, resp)...)
	got, err := tr.ImportCapture(context.Background(), bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if got.Records != 2 || got.Imported != 1 || got.Existing != 0 || got.Incomplete != 1 || len(got.TrafficIDs) != 1 {
		t.Fatalf("wrong event counts: %+v", got)
	}
	sum := sha256.Sum256(input)
	if got.SourceSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("source not hashed from original file: %+v", got)
	}
	id := got.TrafficIDs[0]
	if err := tr.ReadEvidence(context.Background(), []string{id}, func(e EvidenceExchange) error {
		r, err := io.ReadAll(e.Request)
		if err != nil {
			return err
		}
		p, err := io.ReadAll(e.Response)
		if err != nil {
			return err
		}
		if !bytes.Equal(append([]byte(e.ReqHead+"\r\n\r\n"), r...), req) || !bytes.Equal(append([]byte(e.RespHead+"\r\n\r\n"), p...), resp) {
			t.Fatal("raw HTTP was rewritten or truncated")
		}
		if e.URL != "https://evidence.local/home?a=1" || e.Method != "POST" || e.Status != 200 || e.TS != 1795774800 || e.ReqLen != 4 || e.RespLen != 4 {
			t.Fatalf("wrong metadata: %+v", e)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	source, err := tr.CaptureSource(id)
	if err != nil || source == nil || source.Record != 2 || source.CapturedAtMS != 1795774800123 || source.SHA256 != got.SourceSHA256 {
		t.Fatalf("missing source: %+v, %v", source, err)
	}
	reqHash, respHash := sha256.Sum256(req), sha256.Sum256(resp)
	if source.RequestSHA256 != hex.EncodeToString(reqHash[:]) || source.ResponseSHA256 != hex.EncodeToString(respHash[:]) {
		t.Fatalf("raw message hashes lost: %+v", source)
	}
	again, err := tr.ImportCapture(context.Background(), bytes.NewReader(input))
	if err != nil || again.Imported != 0 || again.Existing != 1 || again.Incomplete != 1 {
		t.Fatalf("duplicate file was not idempotent: %+v, %v", again, err)
	}
	if n, err := tr.Count(); err != nil || n != 1 {
		t.Fatalf("count %d, %v", n, err)
	}
}

func TestCaptureImportRejectsWholeInvalidBatch(t *testing.T) {
	req := []byte("GET / HTTP/1.1\r\nHost: evidence.local\r\n\r\n")
	resp := []byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	valid := captureFixture(t, req, resp)
	for _, tc := range []struct {
		name string
		tail []byte
	}{
		{"truncated_json", []byte(`{"time_ms":`)},
		{"wrong_host", captureFixture(t, []byte("GET / HTTP/1.1\r\nHost: other.local\r\n\r\n"), resp)},
		{"wrong_absolute_origin", captureFixture(t, []byte("GET https://other.local/ HTTP/1.1\r\nHost: evidence.local\r\n\r\n"), resp)},
		{"bad_response", captureFixture(t, req, []byte("not an HTTP message"))},
		{"invalid_base64", []byte(`{"time_ms":1795774800123,"host":"evidence.local","port":443,"tls":true,"request":"!","response":"!"}`)},
		{"missing_time", []byte(`{"host":"evidence.local","port":443,"tls":true,"request":null,"response":null}`)},
		{"incomplete_bad_host", captureFixture(t, []byte("GET / HTTP/1.1\r\nHost: other.local\r\n\r\n"), nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := captureStore(t)
			if _, err := tr.ImportCapture(context.Background(), bytes.NewReader(append(append([]byte{}, valid...), tc.tail...))); err == nil {
				t.Fatal("invalid batch accepted")
			}
			if n, _ := tr.Count(); n != 0 {
				t.Fatalf("partial import: %d", n)
			}
		})
	}
}

func TestCaptureImportRejectsEmptyIncompleteOversizeAndCancelled(t *testing.T) {
	tr := captureStore(t)
	for _, input := range []string{"", "  \n", "null", "[]"} {
		if _, err := tr.ImportCapture(context.Background(), strings.NewReader(input)); err == nil {
			t.Fatalf("accepted empty/non-record input %q", input)
		}
	}
	input := captureFixture(t, []byte("GET / HTTP/1.1\r\nHost: evidence.local\r\n\r\n"), nil)
	if _, err := tr.ImportCapture(context.Background(), bytes.NewReader(input)); err == nil {
		t.Fatal("request-only file reported success")
	}
	if _, err := tr.ImportCapture(context.Background(), io.MultiReader(bytes.NewReader(input), strings.NewReader(strings.Repeat(" ", 32<<20)))); err == nil {
		t.Fatal("oversized file accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tr.ImportCapture(ctx, bytes.NewReader(input)); err == nil {
		t.Fatal("cancel ignored")
	}
}

func TestCaptureImportLargeBodyIsCompleteAndSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if tr != nil {
			tr.Close()
		}
	}()
	body := bytes.Repeat([]byte("capture-search-needle\x00"), 17000)
	req := []byte("GET /large HTTP/1.1\r\nHost: evidence.local\r\n\r\n")
	resp := append([]byte("HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\n\r\n"), body...)
	input := captureFixture(t, req, resp)
	got, err := tr.ImportCapture(context.Background(), bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	tr = nil
	tr, err = Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.ReadEvidence(context.Background(), got.TrafficIDs, func(e EvidenceExchange) error {
		b, err := io.ReadAll(e.Response)
		if err == nil && !bytes.Equal(b, body) {
			t.Fatal("blob changed after reopen")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if source, err := tr.CaptureSource(got.TrafficIDs[0]); err != nil || source == nil {
		t.Fatalf("source lost after reopen: %v", err)
	}
	if _, err := tr.DeleteHost("evidence.local"); err != nil {
		t.Fatal(err)
	}
	if source, err := tr.CaptureSource(got.TrafficIDs[0]); err != nil || source != nil {
		t.Fatalf("orphan source after delete: %+v %v", source, err)
	}
}

func TestCaptureImportTransactionRollbackAndConcurrentIdempotency(t *testing.T) {
	tr := captureStore(t)
	req := []byte("GET / HTTP/1.1\r\nHost: evidence.local\r\n\r\n")
	resp := []byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	input := append(captureFixture(t, req, resp), captureFixture(t, req, resp)...)
	if _, err := tr.DB().Exec(`CREATE TRIGGER reject_capture BEFORE INSERT ON capture_sources WHEN NEW.record_number=2 BEGIN SELECT RAISE(ABORT, 'test source write failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.ImportCapture(context.Background(), bytes.NewReader(input)); err == nil {
		t.Fatal("database write failure ignored")
	}
	for _, table := range []string{"exchanges", "exchange_bodies", "capture_sources", "blob_refs"} {
		var n int
		if err := tr.DB().QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("partial batch in %s: %d %v", table, n, err)
		}
	}
	if _, err := tr.DB().Exec(`DROP TRIGGER reject_capture`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan CaptureImportResult, 2)
	failures := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := tr.ImportCapture(context.Background(), bytes.NewReader(input))
			if err != nil {
				failures <- err
			} else {
				results <- r
			}
		}()
	}
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	imported, existing := 0, 0
	for r := range results {
		imported += r.Imported
		existing += r.Existing
	}
	if imported != 2 || existing != 2 {
		t.Fatalf("concurrent duplicate counts: %d/%d", imported, existing)
	}
}

func TestCaptureImportDoesNotSilentlyTruncateOnBlobWriteFailure(t *testing.T) {
	tr := captureStore(t)
	if err := os.WriteFile(filepath.Join(tr.dir, "_blobs", "sha256"), []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("x", 300000)
	resp := []byte("HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\n\r\n" + body)
	input := captureFixture(t, []byte("GET / HTTP/1.1\r\nHost: evidence.local\r\n\r\n"), resp)
	if _, err := tr.ImportCapture(context.Background(), bytes.NewReader(input)); err == nil {
		t.Fatal("blob failure reported success")
	}
	if n, _ := tr.Count(); n != 0 {
		t.Fatalf("failed import left %d rows", n)
	}
}
