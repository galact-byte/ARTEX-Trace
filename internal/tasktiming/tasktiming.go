// Package tasktiming records best-effort task intervals without changing execution results.
package tasktiming

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/Autumn-27/artex/db"
)

type contextKey struct{}
type owner struct {
	pg *db.DB
	id string
}

func WithTask(ctx context.Context, pg *db.DB, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, owner{pg, id})
}

// Start returns an idempotent closer. Unwinding a cancelled operation closes it
// as interrupted; a process crash leaves the row open, never a guessed duration.
func Start(ctx context.Context, kind string) func(error) {
	task, _ := ctx.Value(contextKey{}).(owner)
	return Begin(task.pg, task.id, kind)
}

func Begin(pg *db.DB, taskID, kind string) func(error) {
	id, err := strconv.ParseInt(taskID, 10, 64)
	if pg == nil || err != nil || id <= 0 {
		return func(error) {}
	}
	span, err := pg.BeginTaskTiming(id, kind, time.Now())
	if err != nil {
		log.Printf("[task-timing] begin %s task %s: %v", kind, taskID, err)
		return func(error) {}
	}
	closed := false
	return func(cause error) {
		if closed {
			return
		}
		closed = true
		outcome := "ok"
		if cause != nil {
			outcome = "error"
			if cause == context.Canceled || cause == context.DeadlineExceeded {
				outcome = "interrupted"
			}
		}
		if err := pg.EndTaskTiming(span, time.Now(), outcome); err != nil {
			log.Printf("[task-timing] end %s task %s: %v", kind, taskID, err)
		}
	}
}
