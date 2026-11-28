package llmrec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	"github.com/google/uuid"
)

var budgetOwner = uuid.NewString()

// BudgetOwner identifies live reservations in this server process, never a user.
func BudgetOwner() string { return budgetOwner }

func (r *Recorder) reserveBudget(ctx context.Context, req *llm.CompletionRequest) (func(bool), error) {
	noop := func(bool) {}
	if r.pg == nil || TaskIDFrom(ctx) == "" {
		return noop, nil
	}
	id, err := strconv.ParseInt(TaskIDFrom(ctx), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid task budget id: %w", err)
	}
	if id <= 0 {
		return noop, nil
	}
	// JSON byte length deliberately over-reserves ordinary text inputs. It is not a
	// tokenizer or a billing estimate; providers can bill images/thinking differently.
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	for {
		reservation, err := r.pg.ReserveTokens(ctx, id, budgetOwner, int64(len(body)), int64(req.MaxTokens))
		if errors.Is(err, db.ErrBudgetBusy) {
			timer := time.NewTimer(250 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
				continue
			}
		}
		if err != nil {
			return nil, err
		}
		if reservation == nil {
			return noop, nil
		}
		req.MaxTokens = reservation.OutputTokens
		return func(uncertain bool) {
			if err := r.pg.FinishTokenReservation(reservation.ID, uncertain); err != nil {
				log.Printf("[task-budget] preserve reservation after settlement failure: %v", err)
			}
		}, nil
	}
}
