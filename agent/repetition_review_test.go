package agent

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestRepetitionReviewPreservesInputAndGraphBoundaries(t *testing.T) {
	base := `{"summary":"check","asset_ids":[3],"request_id":9007199254740992}`
	for _, tc := range []struct {
		name, other string
		parents     map[int64][]int64
		wantGroups  int
	}{
		{"same_input", base, nil, 1},
		{"json_key_order", `{"request_id":9007199254740992,"asset_ids":[3],"summary":"check"}`, nil, 1},
		{"different_target", `{"summary":"check","asset_ids":[4],"request_id":9007199254740992}`, nil, 0},
		{"large_request_id", `{"summary":"check","asset_ids":[3],"request_id":9007199254740993}`, nil, 0},
		{"new_evidence_parent", base, map[int64][]int64{1: {8}, 2: {9}}, 0},
		{"parent_order", base, map[int64][]int64{1: {8, 9}, 2: {9, 8}}, 1},
		{"malformed_payload", `{`, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nodes := []*db.Node{{ID: 1, State: "done", Payload: json.RawMessage(base)}, {ID: 2, State: "open", Payload: json.RawMessage(tc.other)}}
			review := repetitionReview(nodes, tc.parents, nil, false)
			groups := review["candidates"].([]*repeatedDirection)
			if len(groups) != tc.wantGroups {
				t.Fatalf("groups=%+v want=%d", groups, tc.wantGroups)
			}
			if !strings.Contains(review["note"].(string), "缺信息") || review["no_open_or_running_in_window"] != false {
				t.Errorf("review concealed missing context or pending work: %+v", review)
			}
		})
	}
	for _, edgeTruncated := range []bool{false, true} {
		nodes := make([]*db.Node, 300)
		for i := range nodes {
			nodes[i] = &db.Node{ID: int64(i + 1), State: "done", Payload: json.RawMessage(base)}
		}
		review := repetitionReview(nodes, nil, nil, edgeTruncated)
		if review["window_complete"] != false {
			t.Error("a capped intent window must not imply exhaustive coverage")
		}
	}
	if review := repetitionReview(nil, nil, nil, true); review["window_complete"] != false {
		t.Error("a capped edge window must not imply exhaustive graph coverage")
	}
}

func TestGraphOverviewSurfacesRepeatedDirectionsWithoutSkippingWork(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	task, err := d.CreateTask("repeat review", "local-only", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	store := d.Exploration(task.ExplorationID)
	parent, err := store.AddNode(db.KindFact, map[string]any{"summary": "new environment version"}, 5, "confirmed", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := NewToolSet(store, "planner")
	first, err := tools.addOneIntent(intentItem{Summary: "Check /CaseSensitive with account A"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetIntentState(first, "done"); err != nil {
		t.Fatal(err)
	}
	second, err := tools.addOneIntent(intentItem{Summary: "Check /CaseSensitive with account A"})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []intentItem{
		{Summary: "Check /CaseSensitive with account B"},
		{Summary: "Check /casesensitive with account A"},
		{Summary: "Check /CaseSensitive with account A", ParentIDs: []json.RawMessage{json.RawMessage(strconv.FormatInt(parent, 10))}},
	} {
		if _, err := tools.addOneIntent(item); err != nil {
			t.Fatal(err)
		}
	}
	fact, err := tools.recordOneFact(factItem{Summary: "No injection observed; enumeration completed", Evidence: "local fixture response", Confidence: "observed", IntentID: json.RawMessage(strconv.FormatInt(first, 10))}, 0)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(tools.graphOverviewData())
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct {
		Review struct {
			CheckedIntents int `json:"checked_intents"`
			Candidates     []struct {
				IntentIDs       []int64 `json:"intent_ids"`
				EvidenceIDs     []int64 `json:"evidence_ids"`
				ReuseAuthorized bool    `json:"reuse_authorized"`
			} `json:"candidates"`
			Note string `json:"note"`
		} `json:"repetition_review"`
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Review.Candidates) != 1 {
		t.Fatalf("planner must see exactly one repeated-input candidate, got %s", data)
	}
	candidate := snapshot.Review.Candidates[0]
	if !reflect.DeepEqual(candidate.IntentIDs, []int64{first, second}) || !reflect.DeepEqual(candidate.EvidenceIDs, []int64{fact}) || candidate.ReuseAuthorized {
		t.Errorf("candidate must preserve evidence without granting reuse: %+v", candidate)
	}
	if snapshot.Review.CheckedIntents != 5 || snapshot.Review.Note == "" {
		t.Errorf("review must disclose its bounded scope: %+v", snapshot.Review)
	}
	if count, err := store.CountOpenIntents(); err != nil || count != 4 {
		t.Errorf("diagnostics must not skip or close directions: open=%d err=%v", count, err)
	}
}
