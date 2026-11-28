package llmpool

import (
	"context"
	"fmt"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestTaskBudgetNeverTriggersModelFailover(t *testing.T) {
	if shouldFailover(context.Background(), fmt.Errorf("wrapped: %w", db.ErrBudgetExceeded)) {
		t.Fatal("a task budget is not a provider health failure; must not switch keys")
	}
}
