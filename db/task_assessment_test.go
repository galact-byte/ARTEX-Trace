package db

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/internal/assessment"
)

func assessmentDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestTaskAssessmentPersistsCanonicalPlanAndQueue(t *testing.T) {
	d := assessmentDB(t)
	task, err := d.CreateTaskWithOptions("test", "goal", TaskCreateOptions{Assessment: &assessment.Input{Kind: "android", Target: "E:/test/app.apk"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.DeleteTask(task.ID) })
	result, err := d.TaskAssessment(task.ID)
	if err != nil || result == nil {
		t.Fatalf("missing persisted plan: %+v %v", result, err)
	}
	if result.Plan.Kind != "android" || len(result.Checks) != 3 {
		t.Fatalf("wrong plan: %+v", result)
	}
	if result.Plan.Calls["package"].Arguments["package_file"] != "E:/test/app.apk" {
		t.Fatal("package execution parameters not persisted")
	}
	seen := map[int64]bool{}
	for _, check := range result.Checks {
		if check.IntentID <= 0 || seen[check.IntentID] || check.Status.Code != "waiting" {
			t.Fatalf("not a real queued intent: %+v", check)
		}
		if check.ID == "device" {
			t.Fatal("static mode incorrectly queues device execution")
		}
		seen[check.IntentID] = true
		var payload json.RawMessage
		if err := d.QueryRow(`SELECT payload FROM exploration_nodes WHERE id=$1 AND exploration_id=$2 AND kind='intent'`, check.IntentID, task.ExplorationID).Scan(&payload); err != nil {
			t.Fatal(err)
		}
		if check.ID == "package" && !strings.Contains(string(payload), `"assessment_call"`) {
			t.Fatalf("execution parameters were only put in a prompt: %s", payload)
		}
		if !strings.Contains(string(payload), "E:/test/app.apk") || !strings.Contains(string(payload), "不得虚构") {
			t.Fatalf("missing executable scope or evidence boundary: %s", payload)
		}
	}
	// Reopening the DB must read the same persisted IDs, not regenerate a checklist.
	other, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	read, err := other.TaskAssessment(task.ID)
	if err != nil || read.Checks[0].IntentID != result.Checks[0].IntentID {
		t.Fatal("plan did not survive reopening", err)
	}
}

func TestTaskAssessmentIsAtomicAndLegacyCompatible(t *testing.T) {
	d := assessmentDB(t)
	legacy, err := d.CreateTask("legacy", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(legacy.ID)
	if result, err := d.TaskAssessment(legacy.ID); err != nil || result != nil {
		t.Fatalf("legacy task acquired invented checklist: %+v %v", result, err)
	}
	var beforeTasks, beforeExps int
	d.QueryRow(`SELECT count(*) FROM tasks`).Scan(&beforeTasks)
	d.QueryRow(`SELECT count(*) FROM explorations`).Scan(&beforeExps)
	if _, err := d.Exec(`ALTER TABLE exploration_nodes ADD CONSTRAINT assessment_test_reject CHECK (NOT (payload ? 'assessment_check_id'))`); err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`ALTER TABLE exploration_nodes DROP CONSTRAINT assessment_test_reject`)
	_, err = d.CreateTaskWithOptions("rollback", "goal", TaskCreateOptions{Assessment: &assessment.Input{Kind: "web", Target: "http://example.test"}})
	if err == nil {
		t.Fatal("expected check insertion failure")
	}
	var afterTasks, afterExps int
	d.QueryRow(`SELECT count(*) FROM tasks`).Scan(&afterTasks)
	d.QueryRow(`SELECT count(*) FROM explorations`).Scan(&afterExps)
	if beforeTasks != afterTasks || beforeExps != afterExps {
		t.Fatalf("partial task leaked: tasks %d/%d explorations %d/%d", beforeTasks, afterTasks, beforeExps, afterExps)
	}
}

func TestTaskAssessmentUsesOnlyOwnedActivityAndRetainsGaps(t *testing.T) {
	d := assessmentDB(t)
	first, err := d.CreateTaskWithOptions("first", "goal", TaskCreateOptions{Assessment: &assessment.Input{Kind: "web", Target: "http://first.test"}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(first.ID)
	second, err := d.CreateTaskWithOptions("second", "goal", TaskCreateOptions{Assessment: &assessment.Input{Kind: "web", Target: "http://second.test"}, SourceTaskIDs: []int64{first.ID}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(second.ID)
	own, _ := d.TaskAssessment(second.ID)
	foreign, _ := d.TaskAssessment(first.ID)
	a, b := own.Checks[0].IntentID, foreign.Checks[0].IntentID
	for _, id := range []int64{a, b} {
		if _, err := d.Exec(`UPDATE exploration_nodes SET state='done' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(`INSERT INTO activity(exploration_id,node_id,kind,tool,is_error,summary) VALUES ($1,$2,'tool_result','Bash',true,'owned error'),($3,$2,'tool_result','Bash',false,'foreign result')`, second.ExplorationID, a, first.ExplorationID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE exploration_nodes SET state='blocked',blocked_reason='缺少测试账号' WHERE id=$1`, own.Checks[1].IntentID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM exploration_nodes WHERE id=$1`, own.Checks[2].IntentID); err != nil {
		t.Fatal(err)
	}
	got, err := d.TaskAssessment(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Checks[0].ToolResults != 1 || got.Checks[0].ToolErrors != 1 || got.Checks[0].LastSummary != "owned error" || got.Checks[0].Status.Code != "recorded" {
		t.Fatalf("foreign or successful verdict leaked: %+v", got.Checks[0])
	}
	if got.Checks[1].Reason != "缺少测试账号" || got.Checks[1].Status.Code != "blocked" {
		t.Fatalf("block reason lost: %+v", got.Checks[1])
	}
	if len(got.Checks) != 5 || got.Checks[2].Status.Code != "missing" {
		t.Fatalf("missing check hidden: %+v", got.Checks)
	}
}
