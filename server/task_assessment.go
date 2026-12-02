package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/internal/assessment"
)

type assessmentPreparationItem struct {
	Title  string `json:"title"`
	Ready  bool   `json:"ready"`
	Detail string `json:"detail"`
}

type assessmentPreparation struct {
	Scope         string                      `json:"scope"`
	CanCreate     bool                        `json:"can_create"`
	Plan          assessment.Plan             `json:"plan"`
	Configuration []assessmentPreparationItem `json:"configuration"`
	Artifact      *assessmentArtifact         `json:"artifact,omitempty"`
}

// This check only resolves existing configuration. It does not touch a target,
// open a device session, probe a provider, or change tool/agent bindings.
func (s *Server) prepareAssessment(input assessment.Input, profiles []int64) (assessmentPreparation, error) {
	plan, err := assessment.Build(input)
	if err != nil {
		return assessmentPreparation{}, err
	}
	result := assessmentPreparation{Scope: "local_inputs_only", CanCreate: true, Plan: plan, Configuration: []assessmentPreparationItem{}}
	add := func(title string, ready bool, detail string) {
		result.Configuration = append(result.Configuration, assessmentPreparationItem{title, ready, detail})
		result.CanCreate = result.CanCreate && ready
	}
	if err := s.validateTaskProfileIDs(profiles); err != nil {
		add("所选模型链", false, err.Error())
	}
	for _, role := range []string{"planner", "worker"} {
		_, _, bound, err := s.agentBindingProvider(role)
		ready := bound && err == nil
		if err == nil && !bound {
			if len(profiles) > 0 {
				_, _, ready = s.providerForProfile(profiles[0])
			} else {
				_, _, ready = s.globalProvider()
			}
		}
		detail := "可解析现有模型配置；尚未请求服务商验证连接、额度或响应"
		if !ready {
			detail = "未找到可用模型配置，请检查任务模型链及该 Agent 的模型绑定"
			if err != nil {
				detail = err.Error()
			}
		}
		add(role+" 模型配置", ready, detail)
	}
	for _, key := range plan.Tools {
		tool, err := s.m.pg.GetTool(key)
		if err != nil {
			return assessmentPreparation{}, err
		}
		ready := tool != nil && tool.Enabled && tool.System && tool.Kind == "builtin"
		bound := false
		if tool != nil {
			for _, role := range tool.Agents {
				if role == "worker" {
					bound = true
				}
			}
		}
		ready = ready && bound
		detail := "原生工具已启用并绑定 worker；文件、依赖与设备需在执行时核实"
		if !ready {
			detail = "所需原生工具未启用、非内置实现或未绑定 worker；请到工具配置核对"
		}
		add(key, ready, detail)
	}
	if err := s.prepareAssessmentInputs(&result, assessment.Input{Kind: plan.Kind, Target: plan.Target, Options: plan.Options}, add); err != nil {
		return assessmentPreparation{}, err
	}
	return result, nil
}

func (s *Server) prepareTaskAssessment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		assessment.Input
		LLMProfileIDs []int64 `json:"llm_profile_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "准备检查参数无效")
		return
	}
	result, err := s.prepareAssessment(req.Input, req.LLMProfileIDs)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, result)
}

func (s *Server) getTaskAssessment(w http.ResponseWriter, r *http.Request) {
	task, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	id, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid task id")
		return
	}
	result, err := s.m.pg.TaskAssessment(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"assessment": result})
}

func (s *Server) applyTaskAssessment(req *createTaskReq) error {
	if req.Assessment == nil {
		return nil
	}
	result, err := s.prepareAssessment(*req.Assessment, req.LLMProfileIDs)
	if err != nil {
		return err
	}
	if !result.CanCreate {
		var reasons []string
		for _, item := range result.Configuration {
			if !item.Ready {
				reasons = append(reasons, item.Title+"："+item.Detail)
			}
		}
		return fmt.Errorf("专项准备未完成：%s", strings.Join(reasons, "；"))
	}
	plan := result.Plan
	req.Assessment = &assessment.Input{Kind: plan.Kind, Target: plan.Target, Options: plan.Options}
	description := strings.TrimSpace(req.Description)
	req.Description = plan.Description
	if description != "" && description != plan.Description {
		req.Description += "\n补充说明：" + description
	}
	goal := strings.TrimSpace(req.Goal)
	req.Goal = plan.Goal
	if goal != "" && goal != plan.Goal {
		req.Goal += "\n补充目标：" + goal
	}
	// The checklist already seeds one intent per check in the creation transaction.
	req.SeedFirstIntent = nil
	return nil
}
