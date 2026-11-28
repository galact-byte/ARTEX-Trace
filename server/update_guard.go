package server

import (
	"net/http"
	"strings"
)

// Mutations finish before restart admission. Streaming reads are deliberately
// excluded so an SSE connection cannot prevent a controlled restart forever.
func (s *Server) updateMutationGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions || strings.HasPrefix(r.URL.Path, "/api/update/") {
			next.ServeHTTP(w, r)
			return
		}
		s.updateWrites.RLock()
		defer s.updateWrites.RUnlock()
		if s.updateStopping.Load() {
			writeErr(w, http.StatusServiceUnavailable, "正在准备更新重启，请稍后重试")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// idleForUpdate is called with HTTP writes, task admission, trigger dispatch and
// archive work excluded. Holding these gates closes the idle-check/admit race.
func (s *Server) idleForUpdate() bool {
	if s.engine != nil && s.m != nil {
		for _, t := range s.m.List() {
			state := t.lifecycleSnapshot()
			if s.engine.inflightCount(t.ID) > 0 || s.engine.ActiveLLMCalls(t.ID) > 0 {
				return false
			}
			if !isTerminalStatus(state.Status) && !state.Paused && !state.Queued && s.engine.Started(t.ID) {
				return false
			}
		}
	}
	for _, busy := range s.chatBusy {
		if busy {
			return false
		}
	}
	for _, active := range s.triggerActive {
		if active > 0 {
			return false
		}
	}
	for _, queue := range s.triggerQ {
		if len(queue) > 0 {
			return false
		}
	}
	if s.side != nil {
		s.side.mu.Lock()
		busy := len(s.side.runs) > 0
		s.side.mu.Unlock()
		if busy {
			return false
		}
	}
	return true
}

func (s *Server) updateRestart(w http.ResponseWriter, r *http.Request) {
	progress, running := updHub.snapshot()
	if running || progress.Phase != "staged" {
		writeErr(w, http.StatusConflict, "请先完成下载与校验")
		return
	}
	if !s.updateWrites.TryLock() {
		writeErr(w, http.StatusConflict, "仍有文件或配置操作，请稍后重试")
		return
	}
	defer s.updateWrites.Unlock()
	s.concMu.Lock()
	defer s.concMu.Unlock()
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	if !s.updateArchives.TryLock() {
		writeErr(w, http.StatusConflict, "仍在归档或恢复任务，请完成后重试")
		return
	}
	defer s.updateArchives.Unlock()
	if !s.idleForUpdate() {
		writeErr(w, http.StatusConflict, "任务或会话仍在运行；新版已下载，请等待完成或暂停任务后重启")
		return
	}
	s.updateStopping.Store(true)
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
	requestRestart()
}
