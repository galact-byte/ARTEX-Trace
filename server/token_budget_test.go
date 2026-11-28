package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTaskBudgetAPIValidationAndReconciliation(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.pg.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	task, err := m.CreateTask("预算 HTTP 测试", "本地目标", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer m.pg.DeleteTask(mustTaskInt(t, task.ID))
	s := &Server{m: m, engine: NewEngine(m)}
	call := func(handler http.HandlerFunc, method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/", strings.NewReader(body))
		req.SetPathValue("id", task.ID)
		w := httptest.NewRecorder()
		handler(w, req)
		return w
	}
	for _, body := range []string{`{}`, `{"limit":-1}`, `{"limit":1.5}`, `{"limit":100} {"limit":200}`, `{"limit":100,"typo":true}`} {
		if w := call(s.updateTokenBudget, "PUT", body); w.Code != 400 {
			t.Fatalf("invalid input %s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if w := call(s.updateTokenBudget, "PUT", `{"limit":100}`); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if w := call(s.getTokenBudget, "GET", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"limit":100`) {
		t.Fatalf("read budget: %d %s", w.Code, w.Body.String())
	}
	if _, err := m.pg.ReserveTokens(context.Background(), mustTaskInt(t, task.ID), "previous-process", 10, 20); err != nil {
		t.Fatal(err)
	}
	if w := call(s.reconcileTokenBudget, "POST", `{"acknowledge":true}`); w.Code != 409 {
		t.Fatalf("cleared running task hold: %d %s", w.Code, w.Body.String())
	}
	if err := m.SetTaskPaused(task.ID, true); err != nil {
		t.Fatal(err)
	}
	if w := call(s.reconcileTokenBudget, "POST", `{}`); w.Code != 400 {
		t.Fatal("reconciliation did not require consent")
	}
	if w := call(s.reconcileTokenBudget, "POST", `{"acknowledge":true}`); w.Code != 200 {
		t.Fatalf("reconcile: %d %s", w.Code, w.Body.String())
	}
}
func mustTaskInt(t *testing.T, id string) int64 {
	t.Helper()
	var value int64
	if _, err := fmt.Sscan(id, &value); err != nil {
		t.Fatal(err)
	}
	return value
}
