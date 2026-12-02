package db

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/Autumn-27/artex/internal/assessment"
)

type AssessmentCheck struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	IntentID    int64             `json:"intent_id,string"`
	State       string            `json:"state"`
	Status      assessment.Status `json:"status"`
	Reason      string            `json:"reason"`
	ToolResults int               `json:"tool_results"`
	ToolErrors  int               `json:"tool_errors"`
	LastSummary string            `json:"last_summary"`
}

type TaskAssessment struct {
	Plan   assessment.Plan   `json:"plan"`
	Checks []AssessmentCheck `json:"checks"`
}

func insertTaskAssessment(tx *sql.Tx, explorationID int64, input assessment.Input) error {
	plan, err := assessment.Build(input)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	var originID int64
	if err := tx.QueryRow(`UPDATE exploration_nodes SET payload=payload || jsonb_build_object('assessment',$2::jsonb) WHERE exploration_id=$1 AND kind='fact' AND state='origin' RETURNING id`, explorationID, string(raw)).Scan(&originID); err != nil {
		return err
	}
	for index, check := range plan.Checks {
		data := map[string]any{"summary": check.Instruction, "assessment_check_id": check.ID}
		if call, ok := plan.Calls[check.ID]; ok {
			data["assessment_call"] = call
		}
		payload, err := json.Marshal(data)
		if err != nil {
			return err
		}
		var intentID int64
		if err := tx.QueryRow(`INSERT INTO exploration_nodes(exploration_id,kind,payload,priority,state,origin) VALUES ($1,'intent',$2,$3,'open','system') RETURNING id`, explorationID, string(payload), len(plan.Checks)-index).Scan(&intentID); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO exploration_edges(exploration_id,src_id,rel,dst_id) VALUES ($1,$2,'spawns',$3)`, explorationID, originID, intentID); err != nil {
			return err
		}
	}
	return nil
}

// TaskAssessment reads the creation-time checklist, including removed checks.
// Activity ownership requires both exploration and node IDs; inherited sources
// and cross-linked records must not inflate this task's execution evidence.
// TaskAssessment resolves only this live exploration's creation-time scope.
func (s *ExplorationStore) TaskAssessment() (*TaskAssessment, error) {
	id, err := s.TaskID()
	if err != nil || id == 0 {
		return nil, err
	}
	return s.db.TaskAssessment(id)
}

func (d *DB) TaskAssessment(taskID int64) (*TaskAssessment, error) {
	var raw []byte
	var explorationID int64
	if err := d.QueryRow(`SELECT t.exploration_id,n.payload->'assessment' FROM tasks t JOIN exploration_nodes n ON n.exploration_id=t.exploration_id AND n.kind='fact' AND n.state='origin' WHERE t.id=$1`, taskID).Scan(&explorationID, &raw); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	result := &TaskAssessment{Checks: []AssessmentCheck{}}
	if err := json.Unmarshal(raw, &result.Plan); err != nil {
		return nil, fmt.Errorf("invalid assessment snapshot: %w", err)
	}
	if result.Plan.Version != 1 || len(result.Plan.Checks) == 0 {
		return nil, fmt.Errorf("unsupported assessment snapshot")
	}
	rows, err := d.Query(`SELECT n.id,n.payload->>'assessment_check_id',n.state,coalesce(nullif(n.blocked_reason,''),n.delete_reason,''),
 (SELECT count(*) FROM activity a WHERE a.exploration_id=n.exploration_id AND a.node_id=n.id AND a.kind='tool_result'),
 (SELECT count(*) FROM activity a WHERE a.exploration_id=n.exploration_id AND a.node_id=n.id AND a.kind='tool_result' AND a.is_error),
 coalesce((SELECT left(a.summary,500) FROM activity a WHERE a.exploration_id=n.exploration_id AND a.node_id=n.id ORDER BY a.id DESC LIMIT 1),'')
 FROM exploration_nodes n WHERE n.exploration_id=$1 AND n.kind='intent' AND n.payload ? 'assessment_check_id' ORDER BY n.id`, explorationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := map[string]AssessmentCheck{}
	for rows.Next() {
		var check AssessmentCheck
		if err := rows.Scan(&check.IntentID, &check.ID, &check.State, &check.Reason, &check.ToolResults, &check.ToolErrors, &check.LastSummary); err != nil {
			return nil, err
		}
		if _, exists := byID[check.ID]; exists {
			return nil, fmt.Errorf("duplicate assessment check %s", check.ID)
		}
		check.Status = assessment.ExecutionStatus(check.State, check.ToolResults)
		byID[check.ID] = check
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, expected := range result.Plan.Checks {
		check, ok := byID[expected.ID]
		if !ok {
			check = AssessmentCheck{ID: expected.ID, Status: assessment.Status{Code: "missing", Label: "检查记录缺失"}, Reason: "原始检查意图已不存在，不能计为已执行"}
		}
		check.Title = expected.Title
		result.Checks = append(result.Checks, check)
	}
	return result, nil
}
