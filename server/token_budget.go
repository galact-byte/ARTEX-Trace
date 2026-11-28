package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
)

func (s *Server) budgetTask(w http.ResponseWriter, r *http.Request) (*Task, int64) {
	raw := r.PathValue("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "无效任务 ID")
		return nil, 0
	}
	task, ok := s.m.Task(raw)
	if !ok || s.engine.IsDeleting(raw) {
		writeErr(w, 404, "任务不存在或正在删除")
		return nil, 0
	}
	return task, id
}

func decodeBudgetRequest(w http.ResponseWriter, r *http.Request, value any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		writeErr(w, 400, "无效预算请求："+err.Error())
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeErr(w, 400, "请求只能包含一个 JSON 对象")
		return false
	}
	return true
}

func (s *Server) handleBudgetStop(taskID string, err error) {
	if !errors.Is(err, db.ErrBudgetExceeded) {
		return
	}
	task, ok := s.m.Task(taskID)
	if !ok || task.lifecycleSnapshot().Paused {
		return
	}
	cause := agent.Causef("paused_for_budget", "任务 Token 预算不足，已暂停", "%v。已保留已有结果；请核对消耗和中断预留，调整预算后手动恢复。", err)
	if _, pauseErr := s.applyTaskControlWithCause(task, "pause", cause); pauseErr != nil {
		log.Printf("[task-budget] pause task %s: %v", taskID, pauseErr)
		return
	}
	s.engine.emitActivity(task, db.Activity{Worker: "system", Kind: "budget_stop", Summary: cause.Short, Detail: cause.Text, IsError: true})
}

func (s *Server) getTokenBudget(w http.ResponseWriter, r *http.Request) {
	task, id := s.budgetTask(w, r)
	if task == nil {
		return
	}
	state, err := s.m.pg.TokenBudget(id, llmrec.BudgetOwner())
	if err != nil {
		log.Printf("[task-budget] read: %v", err)
		writeErr(w, 500, "读取任务预算失败")
		return
	}
	writeJSON(w, 200, state)
}

func (s *Server) updateTokenBudget(w http.ResponseWriter, r *http.Request) {
	task, id := s.budgetTask(w, r)
	if task == nil {
		return
	}
	var body struct {
		Limit *int64 `json:"limit"`
	}
	if !decodeBudgetRequest(w, r, &body) {
		return
	}
	if body.Limit == nil || *body.Limit < 0 || *body.Limit > 9007199254740991 {
		writeErr(w, 400, "预算必须是非负安全整数，0 表示不限")
		return
	}
	if err := s.m.pg.SetTokenBudget(id, *body.Limit); err != nil {
		log.Printf("[task-budget] save: %v", err)
		writeErr(w, 500, "保存任务预算失败")
		return
	}
	s.getTokenBudget(w, r)
}

func (s *Server) reconcileTokenBudget(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Acknowledge bool `json:"acknowledge"`
	}
	if !decodeBudgetRequest(w, r, &body) {
		return
	}
	if !body.Acknowledge {
		writeErr(w, 400, "请先核对服务商账单并明确确认中断预留")
		return
	}
	// Same admission lock as pause/resume: no resume may race reconciliation.
	s.concMu.Lock()
	defer s.concMu.Unlock()
	task, id := s.budgetTask(w, r)
	if task == nil {
		return
	}
	if !task.lifecycleSnapshot().Paused || s.engine.inflightCount(task.ID) != 0 {
		writeErr(w, 409, "请先暂停任务，等待在途调用退出后再核对预留")
		return
	}
	if err := s.m.pg.ClearUncertainBudget(id, llmrec.BudgetOwner()); err != nil {
		log.Printf("[task-budget] reconcile: %v", err)
		writeErr(w, 500, "核对中断预留失败")
		return
	}
	s.getTokenBudget(w, r)
}
