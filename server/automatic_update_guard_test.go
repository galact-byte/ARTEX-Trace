package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Autumn-27/artex/selfupdate"
)

func stagedHubForTest(t *testing.T) {
	t.Helper()
	previous := updHub
	t.Cleanup(func() { updHub = previous })
	updHub = &updateHub{cur: updateProgress{Phase: selfupdate.PhaseStaged, Percent: 100}, subs: map[chan updateProgress]struct{}{}}
}

func TestAutomaticUpdateRestartRefusesActiveConversation(t *testing.T) {
	stagedHubForTest(t)
	s := &Server{chatBusy: map[string]bool{"conversation": true}}
	response := httptest.NewRecorder()
	s.updateRestart(response, httptest.NewRequest(http.MethodPost, "/api/update/restart", nil))
	if response.Code != http.StatusConflict || s.updateStopping.Load() {
		t.Fatalf("active conversation allowed restart: %d %s", response.Code, response.Body.String())
	}
}

func TestAutomaticUpdateRestartRefusesWriteInProgress(t *testing.T) {
	stagedHubForTest(t)
	s := &Server{}
	s.updateWrites.RLock()
	defer s.updateWrites.RUnlock()
	response := httptest.NewRecorder()
	s.updateRestart(response, httptest.NewRequest(http.MethodPost, "/api/update/restart", nil))
	if response.Code != http.StatusConflict || s.updateStopping.Load() {
		t.Fatalf("active mutation allowed restart: %d", response.Code)
	}
}

func TestAutomaticUpdateRestartRefusesArchiveInProgress(t *testing.T) {
	stagedHubForTest(t)
	s := &Server{}
	s.updateArchives.RLock()
	defer s.updateArchives.RUnlock()
	response := httptest.NewRecorder()
	s.updateRestart(response, httptest.NewRequest(http.MethodPost, "/api/update/restart", nil))
	if response.Code != http.StatusConflict || s.updateStopping.Load() {
		t.Fatalf("active archive allowed restart: %d", response.Code)
	}
}

func TestAutomaticUpdateIdleRequiresTasksAndCallsToFinish(t *testing.T) {
	for _, test := range []struct {
		name                                   string
		paused, queued, started, calling, want bool
	}{
		{name: "not-started", want: true},
		{name: "running", started: true},
		{name: "paused", paused: true, started: true, want: true},
		{name: "queued", queued: true, started: true, want: true},
		{name: "pause-still-draining", paused: true, started: true, calling: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			task := &Task{ID: "1", Paused: test.paused, Queued: test.queued}
			manager := &Manager{tasks: map[string]*Task{task.ID: task}}
			engine := NewEngine(manager)
			if test.started {
				engine.started.Store(task.ID, true)
			}
			if test.calling {
				engine.BeginLLMCall(task.ID)
				defer engine.EndLLMCall(task.ID)
			}
			server := &Server{m: manager, engine: engine}
			if got := server.idleForUpdate(); got != test.want {
				t.Fatalf("idle=%v, want %v", got, test.want)
			}
		})
	}
}

func TestAutomaticUpdateMaintenanceRejectsWritesButKeepsStatusReadable(t *testing.T) {
	s := &Server{}
	s.updateStopping.Store(true)
	called := false
	handler := s.updateMutationGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(http.StatusOK) }))
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		called = false
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(method, "/api/tasks", nil))
		if called || response.Code != http.StatusServiceUnavailable {
			t.Fatalf("maintenance admitted %s: %d", method, response.Code)
		}
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if response.Code != http.StatusOK || !called {
		t.Fatalf("status unavailable during maintenance: %d", response.Code)
	}
}
