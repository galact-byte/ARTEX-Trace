package traffic

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Private capture files are deliberately not checked into the repository.
func TestCaptureImportRealMiniappFile(t *testing.T) {
	path := os.Getenv("ARTEX_TEST_MINIAPP_CAPTURE")
	if path == "" {
		t.Skip("ARTEX_TEST_MINIAPP_CAPTURE is not set")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tr := captureStore(t)
	result, err := tr.ImportCapture(context.Background(), bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if result.Records != 80 || result.Imported != 40 || result.Incomplete != 40 || len(result.TrafficIDs) != 40 {
		t.Fatalf("unexpected capture counts: %+v", result)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	var complete []captureEvent
	var positions []int
	hosts := map[string]int{}
	for i := 1; ; i++ {
		var event captureEvent
		err := decoder.Decode(&event)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if event.Response != nil {
			complete = append(complete, event)
			positions = append(positions, i)
			hosts[event.Host]++
		}
	}
	checked := 0
	err = tr.ReadEvidence(context.Background(), result.TrafficIDs, func(e EvidenceExchange) error {
		event := complete[checked]
		request, err := io.ReadAll(e.Request)
		if err != nil {
			return err
		}
		response, err := io.ReadAll(e.Response)
		if err != nil {
			return err
		}
		if !bytes.Equal(append([]byte(e.ReqHead+"\r\n\r\n"), request...), event.Request) || !bytes.Equal(append([]byte(e.RespHead+"\r\n\r\n"), response...), event.Response) {
			t.Fatalf("raw bytes differ at complete exchange %d", checked+1)
		}
		if e.TS != event.TimeMS/1000 || e.Status != 200 {
			t.Fatalf("metadata differ at exchange %d", checked+1)
		}
		checked++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range result.TrafficIDs {
		source, err := tr.CaptureSource(id)
		if err != nil || source == nil || source.SHA256 != captureSHA(raw) || source.Record != positions[i] || source.RequestSHA256 != captureSHA(complete[i].Request) || source.ResponseSHA256 != captureSHA(complete[i].Response) || source.CapturedAtMS != complete[i].TimeMS {
			t.Fatalf("provenance differs at exchange %d: %v", i+1, err)
		}
	}
	if checked != 40 || len(hosts) != 2 {
		t.Fatalf("actual scope mismatch: %d exchanges, %d hosts", checked, len(hosts))
	}
	again, err := tr.ImportCapture(context.Background(), bytes.NewReader(raw))
	if err != nil || again.Imported != 0 || again.Existing != 40 {
		t.Fatalf("real source not idempotent: %+v %v", again, err)
	}
	if dir := os.Getenv("ARTEX_TEST_MINIAPP_OUTPUT"); dir != "" {
		b, err := json.MarshalIndent(map[string]any{"source_sha256": result.SourceSHA256, "records": result.Records, "complete": checked, "incomplete": result.Incomplete, "hosts": hosts, "wire_bytes_equal": true, "source_metadata_equal": true, "duplicate_existing": again.Existing, "active_requests_sent": 0}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "real-capture-traffic-check.json"), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("verified %d original wire request/response pairs, %d incomplete events excluded, %d hosts; no replay", checked, result.Incomplete, len(hosts))
}
