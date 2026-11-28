package server

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestTaskDetailReportsLatestPersistedProgress(t *testing.T) {
	s, recorded, request := trafficEvidenceServer(t)
	finding, err := s.m.pg.GetFinding(recorded.FindingID)
	if err != nil || finding.TaskID == nil {
		t.Fatalf("fixture finding missing: %v", err)
	}
	taskID := fmt.Sprint(*finding.TaskID)
	task, ok := s.m.Task(taskID)
	if !ok {
		t.Fatal("fixture task missing")
	}
	for _, summary := range []string{"earlier progress", "latest persisted progress"} {
		if _, err := task.Store.AppendActivity(db.Activity{Worker: "system", Kind: "system", Summary: summary}); err != nil {
			t.Fatal(err)
		}
	}
	response := request("GET", "/api/tasks/"+taskID, "")
	var got struct {
		LastActivity int64       `json:"last_activity_unix"`
		LastProgress ActivityDTO `json:"last_progress"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &got) != nil {
		t.Fatalf("task detail: %d %s", response.Code, response.Body)
	}
	if got.LastActivity <= 0 || got.LastProgress.Summary != "latest persisted progress" {
		t.Fatalf("missing persisted handoff: %+v", got)
	}
}
