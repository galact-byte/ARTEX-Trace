package db

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func budgetFixture(t *testing.T) (*DB, int64) {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.EnsureLLMUsageTable(); err != nil {
		d.Close()
		t.Fatal(err)
	}
	task, err := d.CreateTask("预算测试", "本地可控目标", nil, 0, 0)
	if err != nil {
		d.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID); _ = d.Close() })
	return d, task.ID
}
func TestTokenBudgetSerializesConcurrentReservations(t *testing.T) {
	d, id := budgetFixture(t)
	if err := d.SetTokenBudget(id, 100); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var held int64
	var failures []error
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := d.ReserveTokens(context.Background(), id, "process-a", 10, 70)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && !errors.Is(err, ErrBudgetBusy) {
				failures = append(failures, err)
			}
			if r != nil {
				held += r.Tokens
			}
		}()
	}
	wg.Wait()
	if len(failures) > 0 {
		t.Fatal(failures)
	}
	if held > 100 || held < 1 {
		t.Fatalf("reservations exceed budget or none admitted: %d", held)
	}
	state, err := d.TokenBudget(id, "process-a")
	if err != nil {
		t.Fatal(err)
	}
	if state.Reserved != held {
		t.Fatalf("reserved=%d want=%d", state.Reserved, held)
	}
}
func TestTokenBudgetUsesPersistedUsageAndSurvivesReopen(t *testing.T) {
	d, id := budgetFixture(t)
	if err := d.SetTokenBudget(id, 100); err != nil {
		t.Fatal(err)
	}
	if err := d.InsertLLMUsage(&LLMUsage{TaskID: fmt.Sprint(id), InputTokens: 30, OutputTokens: 20, CacheRead: 5, CacheWrite: 5}); err != nil {
		t.Fatal(err)
	}
	other, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	r, err := other.ReserveTokens(context.Background(), id, "process-b", 10, 80)
	if err != nil {
		t.Fatal(err)
	}
	if r.OutputTokens != 30 || r.Tokens != 40 {
		t.Fatalf("output=%d reserved=%d; want 30/40", r.OutputTokens, r.Tokens)
	}
	state, err := other.TokenBudget(id, "process-b")
	if err != nil {
		t.Fatal(err)
	}
	if state.Spent != 60 {
		t.Fatalf("spent reset after reopen: %+v", state)
	}
}
func TestTokenBudgetRetainsUncertainCallsUntilAcknowledged(t *testing.T) {
	d, id := budgetFixture(t)
	if err := d.SetTokenBudget(id, 100); err != nil {
		t.Fatal(err)
	}
	r, err := d.ReserveTokens(context.Background(), id, "old-process", 10, 90)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReserveTokens(context.Background(), id, "new-process", 1, 1); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("orphaned hold silently freed: %v", err)
	}
	state, err := d.TokenBudget(id, "new-process")
	if err != nil {
		t.Fatal(err)
	}
	if state.Uncertain != 100 {
		t.Fatalf("unknown hold missing: %+v", state)
	}
	if err := d.FinishTokenReservation(r.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := d.ClearUncertainBudget(id, "new-process"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReserveTokens(context.Background(), id, "new-process", 1, 1); err != nil {
		t.Fatal(err)
	}
}
func TestTokenBudgetRejectsInvalidLimitsAndPreservesActiveHolds(t *testing.T) {
	d, id := budgetFixture(t)
	if err := d.SetTokenBudget(id, -1); err == nil {
		t.Fatal("negative budget accepted")
	}
	if err := d.SetTokenBudget(id, 100); err != nil {
		t.Fatal(err)
	}
	r, err := d.ReserveTokens(context.Background(), id, "active", 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ClearUncertainBudget(id, "active"); err != nil {
		t.Fatal(err)
	}
	s, err := d.TokenBudget(id, "active")
	if err != nil {
		t.Fatal(err)
	}
	if s.Reserved != 30 {
		t.Fatal("cleared live request")
	}
	if err := d.FinishTokenReservation(r.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := d.SetTokenBudget(id, 0); err != nil {
		t.Fatal(err)
	}
	if r, err := d.ReserveTokens(context.Background(), id, "active", 999, 999); err != nil || r != nil {
		t.Fatalf("disabled budget changed request: %+v %v", r, err)
	}
}
