package server

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestTaskListReportsLatestPersistedProgress(t *testing.T) {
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
	for _, summary := range []string{"earlier list progress", "latest list progress"} {
		if _, err := task.Store.AppendActivity(db.Activity{Worker: "system", Kind: "system", Summary: summary}); err != nil {
			t.Fatal(err)
		}
	}
	empty, err := s.m.CreateTask("no execution yet", "local only", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	response := request("GET", "/api/tasks", "")
	var got struct {
		Tasks []TaskDTO `json:"tasks"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &got) != nil {
		t.Fatalf("task list: %d %s", response.Code, response.Body)
	}
	found := false
	for _, dto := range got.Tasks {
		if dto.ID == taskID {
			found = true
			if dto.LastProgress == nil || dto.LastProgress.Summary != "latest list progress" || dto.LastProgress.Kind != "system" || dto.LastActivity <= 0 {
				t.Fatalf("list omitted latest persisted progress: %+v", dto.LastProgress)
			}
		}
		if dto.ID == empty.ID && dto.LastProgress != nil {
			t.Fatalf("empty task inherited another task's progress: %+v", dto.LastProgress)
		}
	}
	if !found {
		t.Fatal("task missing from list")
	}
}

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
