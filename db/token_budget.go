package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Autumn-27/artex/internal/taskbudget"
	"github.com/google/uuid"
)

var (
	ErrBudgetExceeded = taskbudget.Exceeded
	ErrBudgetBusy     = errors.New("任务预算已被在途调用预留")
)

// TokenBudgetState separates provider-reported usage from conservative holds.
type TokenBudgetState struct {
	Limit     int64 `json:"limit"`
	Spent     int64 `json:"spent"`
	Reserved  int64 `json:"reserved"`
	Uncertain int64 `json:"uncertain"`
}

type TokenReservation struct {
	ID           string
	Tokens       int64
	OutputTokens int
}

const budgetSpentSQL = `SELECT COALESCE(SUM(input_tokens::bigint+output_tokens::bigint+cache_read::bigint+cache_write::bigint),0) FROM llm_usage WHERE task_id=$1`

func (d *DB) SetTokenBudget(taskID, limit int64) error {
	if limit < 0 || limit > 9007199254740991 {
		return errors.New("Token 预算必须是 0 到 9007199254740991 的整数（0 表示不限）")
	}
	_, err := d.Exec(`INSERT INTO task_token_budgets(task_id,token_limit) VALUES($1,$2) ON CONFLICT(task_id) DO UPDATE SET token_limit=EXCLUDED.token_limit`, taskID, limit)
	return err
}

func (d *DB) TokenBudget(taskID int64, owner string) (TokenBudgetState, error) {
	var s TokenBudgetState
	err := d.QueryRow(`SELECT COALESCE((SELECT token_limit FROM task_token_budgets WHERE task_id=$1),0)`, taskID).Scan(&s.Limit)
	if err != nil {
		return s, err
	}
	if err = d.QueryRow(budgetSpentSQL, fmt.Sprint(taskID)).Scan(&s.Spent); err != nil {
		return s, err
	}
	err = d.QueryRow(`SELECT COALESCE(SUM(tokens),0),COALESCE(SUM(tokens) FILTER(WHERE owner<>$2 OR uncertain),0) FROM task_token_reservations WHERE task_id=$1`, taskID, owner).Scan(&s.Reserved, &s.Uncertain)
	return s, err
}

// ReserveTokens serializes all providers/workers for the same task in PostgreSQL.
// An unconfigured/zero limit leaves the original completion request unchanged.
func (d *DB) ReserveTokens(ctx context.Context, taskID int64, owner string, input, output int64) (*TokenReservation, error) {
	if input < 0 || output < 0 || input > 9007199254740991 || output > 9007199254740991 {
		return nil, errors.New("invalid token reservation")
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var limit int64
	err = tx.QueryRowContext(ctx, `SELECT token_limit FROM task_token_budgets WHERE task_id=$1 FOR UPDATE`, taskID).Scan(&limit)
	if errors.Is(err, sql.ErrNoRows) || err == nil && limit == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var spent, reserved, running int64
	if err = tx.QueryRowContext(ctx, budgetSpentSQL, fmt.Sprint(taskID)).Scan(&spent); err != nil {
		return nil, err
	}
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(tokens),0),COALESCE(SUM(tokens) FILTER(WHERE owner=$2 AND NOT uncertain),0) FROM task_token_reservations WHERE task_id=$1`, taskID, owner).Scan(&reserved, &running)
	if err != nil {
		return nil, err
	}
	available := limit - spent - reserved
	if available <= input {
		if running > 0 {
			return nil, ErrBudgetBusy
		}
		return nil, ErrBudgetExceeded
	}
	if output == 0 || output > available-input {
		output = available - input
	}
	r := &TokenReservation{ID: uuid.NewString(), Tokens: input + output, OutputTokens: int(output)}
	_, err = tx.ExecContext(ctx, `INSERT INTO task_token_reservations(id,task_id,owner,tokens) VALUES($1,$2,$3,$4)`, r.ID, taskID, owner, r.Tokens)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return r, nil
}

// Keep unresolved usage charged conservatively until an operator acknowledges it.
func (d *DB) FinishTokenReservation(id string, uncertain bool) error {
	if uncertain {
		_, err := d.Exec(`UPDATE task_token_reservations SET uncertain=true WHERE id=$1`, id)
		return err
	}
	_, err := d.Exec(`DELETE FROM task_token_reservations WHERE id=$1`, id)
	return err
}

// The HTTP caller must require a paused task and explicit acknowledgement.
// Holds owned by this process's live calls are never cleared.
func (d *DB) ClearUncertainBudget(taskID int64, owner string) error {
	_, err := d.Exec(`DELETE FROM task_token_reservations WHERE task_id=$1 AND (owner<>$2 OR uncertain)`, taskID, owner)
	return err
}
