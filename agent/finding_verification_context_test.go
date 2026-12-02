package agent

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func verificationTask(t *testing.T, d *db.DB) *db.Task {
	t.Helper()
	task, err := d.CreateTaskWithOptions("verification context", "distinguish evidence from claims", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	return task
}

func verificationFinding(t *testing.T, d *db.DB, task *db.Task, evidence string) (int64, int64) {
	t.Helper()
	node, err := d.Exploration(task.ExplorationID).AddNode(db.KindFinding, map[string]any{"summary": "claim", "evidence": "payload must not certify this finding", "verification": map[string]any{"tier": "verified"}}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	fid, err := d.AddFinding(task.ID, node, "test", "test", "high", "claim", evidence, "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM conversations WHERE id IN (SELECT conversation_id FROM finding_retests WHERE finding_id=$1)`, fid)
		_, _ = d.DeleteFinding(fid)
	})
	return fid, node
}

func verificationRetest(t *testing.T, d *db.DB, fid int64, verdict, terminal string) {
	t.Helper()
	r, c, created, err := d.CreateFindingRetest(t.Context(), fid, "controlled context regression")
	if err != nil || !created {
		t.Fatalf("create retest: created=%t err=%v", created, err)
	}
	if ok, err := d.StartFindingRetest(t.Context(), r.ID); err != nil || !ok {
		t.Fatalf("start retest: %t %v", ok, err)
	}
	if verdict != "" {
		if err := d.RecordFindingRetestResult(t.Context(), c.ID, verdict, "controlled result", "controlled evidence"); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.FinishFindingRetest(r.ID, terminal, ""); err != nil {
		t.Fatal(err)
	}
}

func verificationMap(t *testing.T, value any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func assertVerificationContext(t *testing.T, tools *ToolSet, node int64, tier, verdict string) {
	t.Helper()
	overview := verificationMap(t, tools.graphOverviewData())
	summary, ok := overview["finding_verification"].(map[string]any)
	if !ok || summary["available"] != true || summary["total"] != float64(1) || summary[tier] != float64(1) {
		t.Errorf("overview must classify current evidence: %#v", summary)
	}
	if tier == "verified" && summary[verdict] != float64(1) {
		t.Errorf("fixed and reproduced must be separate: %#v", summary)
	}
	for name, entries := range map[string]any{
		"overview": overview["finding_list"],
		"list":     callReadJSON(t, tools.listFindings(), `{}`),
	} {
		list, ok := entries.([]any)
		if !ok || len(list) != 1 {
			t.Errorf("%s entries: %#v", name, entries)
			continue
		}
		item := list[0].(map[string]any)
		v, ok := item["verification"].(map[string]any)
		if !ok || v["tier"] != tier || (verdict != "" && v["verdict"] != verdict) {
			t.Errorf("%s loses verification: %#v", name, item)
		}
	}
	detail := callReadJSON(t, tools.nodeDetail(), fmt.Sprintf(`{"id":%d}`, node)).(map[string]any)
	v, ok := detail["verification"].(map[string]any)
	if !ok || v["tier"] != tier || (verdict != "" && v["verdict"] != verdict) {
		t.Errorf("detail loses verification: %#v", detail)
	}
}

func TestFindingVerificationContextFollowsLatestEvidence(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	task := verificationTask(t, d)
	fid, node := verificationFinding(t, d, task, "")
	tools := NewToolSet(d.Exploration(task.ExplorationID), "planner")
	t.Run("payload_and_triage_do_not_certify", func(t *testing.T) {
		if _, err := d.SetFindingStatus(fid, db.FindingConfirmed); err != nil {
			t.Fatal(err)
		}
		assertVerificationContext(t, tools, node, "clue", "")
	})
	t.Run("evidence_is_pending", func(t *testing.T) {
		if _, err := d.Exec(`UPDATE findings SET evidence='observed output' WHERE id=$1`, fid); err != nil {
			t.Fatal(err)
		}
		assertVerificationContext(t, tools, node, "pending", "")
	})
	t.Run("reproduced", func(t *testing.T) {
		verificationRetest(t, d, fid, "reproduced", "completed")
		assertVerificationContext(t, tools, node, "verified", "reproduced")
	})
	t.Run("fixed_is_not_current_vulnerability", func(t *testing.T) {
		verificationRetest(t, d, fid, "fixed", "completed")
		assertVerificationContext(t, tools, node, "verified", "fixed")
	})
	t.Run("newer_interruption_supersedes_success", func(t *testing.T) {
		verificationRetest(t, d, fid, "", "stopped")
		assertVerificationContext(t, tools, node, "pending", "")
	})
	t.Run("changed_evidence_invalidates_old_verification", func(t *testing.T) {
		verificationRetest(t, d, fid, "reproduced", "completed")
		if _, err := d.Exec(`UPDATE findings SET evidence='new output' WHERE id=$1`, fid); err != nil {
			t.Fatal(err)
		}
		assertVerificationContext(t, tools, node, "pending", "reproduced")
	})
}

func TestFindingVerificationContextKeepsRelatedTasksSeparate(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	source := verificationTask(t, d)
	fid, node := verificationFinding(t, d, source, "observed output")
	verificationRetest(t, d, fid, "fixed", "completed")
	current, err := d.CreateTaskWithOptions("consumer", "read source", db.TaskCreateOptions{SourceTaskIDs: []int64{source.ID}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(current.ID) })
	tools := NewToolSet(d.Exploration(current.ExplorationID), "planner")
	overview := verificationMap(t, tools.graphOverviewData())
	local, ok := overview["finding_verification"].(map[string]any)
	if !ok || local["total"] != float64(0) {
		t.Errorf("source contaminated local totals: %#v", local)
	}
	related := overview["related_tasks"].([]any)[0].(map[string]any)
	summary, ok := related["finding_verification"].(map[string]any)
	if !ok || summary["fixed"] != float64(1) {
		t.Errorf("source verification lost: %#v", related)
	}
	item := related["recent_findings"].([]any)[0].(map[string]any)
	v, ok := item["verification"].(map[string]any)
	if !ok || v["tier"] != "verified" || v["verdict"] != "fixed" || item["inherited"] != true {
		t.Errorf("source finding mislabeled: %#v", item)
	}
	detail := callReadJSON(t, tools.nodeDetail(), fmt.Sprintf(`{"id":%d}`, node)).(map[string]any)
	if _, ok := detail["verification"].(map[string]any); !ok {
		t.Error("source node detail has no verification")
	}
	if err := d.DeleteTask(source.ID); err != nil {
		t.Fatal(err)
	}
	overview = verificationMap(t, tools.graphOverviewData())
	if len(overview["related_tasks"].([]any)) != 0 {
		t.Error("deleted source remains visible")
	}
}

func TestFindingVerificationContextReadFailureIsNotEmptySuccess(t *testing.T) {
	d := testDB(t)
	tools := NewToolSet(d.Exploration(0), "planner")
	d.Close()
	result, err := tools.listFindings().Call(t.Context(), json.RawMessage(`{}`), nil)
	if err == nil && !result.IsError {
		t.Fatalf("unavailable findings must not become a successful empty list: %s", result.Flatten())
	}
}

func TestFindingVerificationContextCountsBeyondRecentWindow(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	task := verificationTask(t, d)
	if _, err := d.Exec(`INSERT INTO exploration_nodes(exploration_id,kind,payload,state) SELECT $1,'finding','{"summary":"legacy claim","evidence":"not certified"}'::jsonb,'confirmed' FROM generate_series(1,1005)`, task.ExplorationID); err != nil {
		t.Fatal(err)
	}
	tools := NewToolSet(d.Exploration(task.ExplorationID), "planner")
	overview := verificationMap(t, tools.graphOverviewData())
	if overview["findings_total"] != float64(1005) {
		t.Errorf("total truncated to read window: %v", overview["findings_total"])
	}
	summary, ok := overview["finding_verification"].(map[string]any)
	if !ok || summary["clue"] != float64(1005) || summary["verified"] != float64(0) {
		t.Errorf("unlinked legacy nodes must remain clues: %#v", summary)
	}
	if len(overview["finding_list"].([]any)) != 10 {
		t.Error("recent window not bounded")
	}
}
