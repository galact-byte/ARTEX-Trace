package server

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func assessmentProfile(t *testing.T, s *Server) int64 {
	t.Helper()
	id, err := s.m.pg.SaveProfile(&db.LLMProfile{Name: "assessment fixture", Format: "openai", Model: "fixture-model", BaseURL: "http://127.0.0.1:9", APIKey: "fixture-not-a-real-key"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.m.pg.DeleteProfile(id) })
	return id
}

func TestAssessmentPreparationIsReadOnlyAndNeverClaimsRuntimeReady(t *testing.T) {
	s, _, req := trafficEvidenceServer(t)
	profile := assessmentProfile(t, s)
	var before int
	s.m.pg.QueryRow(`SELECT count(*) FROM tasks`).Scan(&before)
	project, _ := json.Marshal(assessmentProject(t))
	body := fmt.Sprintf(`{"kind":"miniapp","target":%s,"llm_profile_ids":[%d]}`, project, profile)
	w := req("POST", "/api/assessments/prepare", body)
	if w.Code != 200 {
		t.Fatalf("prepare=%d %s", w.Code, w.Body.String())
	}
	var result struct {
		CanCreate bool   `json:"can_create"`
		Scope     string `json:"scope"`
		Plan      struct {
			Kind   string `json:"kind"`
			Checks []any  `json:"checks"`
		} `json:"plan"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.CanCreate || result.Scope != "local_inputs_only" || result.Plan.Kind != "miniapp" || len(result.Plan.Checks) != 3 {
		t.Fatalf("wrong preparation: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "fixture-not-a-real-key") {
		t.Fatal("credential leaked")
	}
	var after int
	s.m.pg.QueryRow(`SELECT count(*) FROM tasks`).Scan(&after)
	if before != after {
		t.Fatal("preparation created a task")
	}
	tool, err := s.m.pg.GetTool("inspect_miniapp")
	if err != nil || tool == nil {
		t.Fatal("missing native tool", err)
	}
	agents, _ := json.Marshal(tool.Agents)
	t.Cleanup(func() { s.m.pg.UpdateTool(tool.Key, tool.Description, tool.Schema, agents, tool.Enabled) })
	if err := s.m.pg.UpdateTool(tool.Key, tool.Description, tool.Schema, agents, false); err != nil {
		t.Fatal(err)
	}
	w = req("POST", "/api/assessments/prepare", body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"can_create":false`) {
		t.Fatalf("disabled tool incorrectly ready: %d %s", w.Code, w.Body.String())
	}
	w = req("POST", "/api/tasks", fmt.Sprintf(`{"assessment":{"kind":"miniapp","target":%s},"llm_profile_ids":[%d]}`, project, profile))
	if w.Code != 400 {
		t.Fatalf("creation bypassed readiness: %d %s", w.Code, w.Body.String())
	}
	w = req("POST", "/api/assessments/prepare", `{"kind":"unknown","target":"anything"}`)
	if w.Code != 400 {
		t.Fatalf("invalid preparation accepted: %d", w.Code)
	}
}

func TestAssessmentLocalTargetNeverSeedsAnInternetHost(t *testing.T) {
	s, _, req := trafficEvidenceServer(t)
	profile := assessmentProfile(t, s)
	project, _ := json.Marshal(assessmentProject(t))
	w := req("POST", "/api/tasks", fmt.Sprintf(`{"assessment":{"kind":"miniapp","target":%s},"description":"离线分析 https://unrelated.test 只是文档引用","llm_profile_ids":[%d]}`, project, profile))
	if w.Code != 201 {
		t.Fatalf("create=%d %s", w.Code, w.Body.String())
	}
	var task struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.m.DeleteTask(task.ID, DeleteTaskOptions{}) })
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	scopes, err := s.m.pg.Assets().ListTaskScope(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(scopes) != 0 {
		t.Fatalf("package path or reference created network scope: %+v", scopes)
	}
	var assets int
	if err := s.m.pg.QueryRow(`SELECT count(*) FROM task_asset_links WHERE task_id=$1`, id).Scan(&assets); err != nil {
		t.Fatal(err)
	}
	if assets != 0 {
		t.Fatalf("package path seeded %d unauthorized network assets", assets)
	}
}

func TestAssessmentTaskCreateAndReadThroughAPI(t *testing.T) {
	s, f, req := trafficEvidenceServer(t)
	profile := assessmentProfile(t, s)
	w := req("POST", "/api/tasks", fmt.Sprintf(`{"assessment":{"kind":"web","target":"http://assessment.test"},"llm_profile_ids":[%d],"seed_first_intent":true}`, profile))
	if w.Code != 201 {
		t.Fatalf("create=%d %s", w.Code, w.Body.String())
	}
	var task struct {
		ID          string `json:"id"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(task.Description, "http://assessment.test") {
		t.Fatalf("canonical target missing: %+v", task)
	}
	t.Cleanup(func() { s.m.DeleteTask(task.ID, DeleteTaskOptions{}) })
	w = req("GET", "/api/tasks/"+task.ID+"/assessment", "")
	if w.Code != 200 {
		t.Fatalf("read=%d %s", w.Code, w.Body.String())
	}
	var snapshot struct {
		Assessment *db.TaskAssessment `json:"assessment"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Assessment == nil || len(snapshot.Assessment.Checks) != 5 {
		t.Fatalf("checklist missing: %s", w.Body.String())
	}
	current, _ := s.m.Task(task.ID)
	var intents int
	s.m.pg.QueryRow(`SELECT count(*) FROM exploration_nodes WHERE exploration_id=$1 AND kind='intent'`, current.ExpID).Scan(&intents)
	if intents != 5 {
		t.Fatalf("duplicate seed intent: %d", intents)
	}
	var legacyID int64
	if err := s.m.pg.QueryRow(`SELECT task_id FROM findings WHERE id=$1`, f.FindingID).Scan(&legacyID); err != nil {
		t.Fatal(err)
	}
	w = req("GET", fmt.Sprintf("/api/tasks/%d/assessment", legacyID), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"assessment":null`) {
		t.Fatalf("legacy empty state: %d %s", w.Code, w.Body.String())
	}
	w = req("GET", "/api/tasks/99999999/assessment", "")
	if w.Code != 404 {
		t.Fatalf("missing task=%d", w.Code)
	}
}
