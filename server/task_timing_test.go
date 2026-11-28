package server

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestTaskTimingAPIReportsMissingHistoryWithoutInventingDuration(t *testing.T) {
	s, recorded, request := trafficEvidenceServer(t)
	finding, err := s.m.pg.GetFinding(recorded.FindingID)
	if err != nil || finding.TaskID == nil {
		t.Fatalf("fixture: %v", err)
	}
	taskID := fmt.Sprint(*finding.TaskID)
	response := request("GET", "/api/tasks/"+taskID+"/timing", "")
	var got struct {
		ObservedMs int64  `json:"observed_ms"`
		Unfinished int    `json:"unfinished"`
		Scope      string `json:"scope"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &got) != nil {
		t.Fatalf("timing endpoint: %d %s", response.Code, response.Body)
	}
	if got.ObservedMs != 0 || got.Unfinished != 0 || got.Scope != "recorded_intervals_only" {
		t.Fatalf("missing history was treated as measured task duration: %+v", got)
	}
	if response := request("GET", "/api/tasks/999999999999/timing", ""); response.Code != 404 {
		t.Fatalf("missing task: %d %s", response.Code, response.Body)
	}
	if response := request("GET", "/api/tasks/invalid/timing", ""); response.Code != 400 {
		t.Fatalf("invalid task id: %d %s", response.Code, response.Body)
	}
}
