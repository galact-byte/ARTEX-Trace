package server

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/Autumn-27/artex/internal/tasktiming"
)

func timedBackoff(ctx context.Context, delay time.Duration) bool {
	end := tasktiming.Start(ctx, "backoff")
	done := sleepCtx(ctx, delay)
	end(ctx.Err())
	return done
}

func (s *Server) taskTiming(w http.ResponseWriter, r *http.Request) {
	task, id := s.budgetTask(w, r)
	if task == nil {
		return
	}
	stats, err := s.m.pg.TaskTiming(id)
	if err != nil {
		log.Printf("[task-timing] read task %d: %v", id, err)
		writeErr(w, 500, "读取任务耗时失败")
		return
	}
	writeJSON(w, 200, stats)
}
