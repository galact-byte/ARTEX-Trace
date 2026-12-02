package miniappcapture

import (
	"context"
	"errors"
	"time"
)

type Routing interface {
	Apply(context.Context) error
	Restore(context.Context) error
}
type Recorder interface {
	Start(context.Context) error
	Stop() error
}
type SessionResult struct {
	State    string `json:"state"`
	Restored bool   `json:"restored"`
	Error    string `json:"error,omitempty"`
}

// The recorder outlives temporary routing, including ambiguous apply failures.
// A fresh cleanup context is essential when the owning task has been cancelled.
func RunSession(ctx context.Context, duration time.Duration, route Routing, recorder Recorder, ready func()) (result SessionResult) {
	result.State = "observed"
	var failure error
	defer func() {
		failure = errors.Join(failure, recorder.Stop())
		if failure != nil {
			result.Error = failure.Error()
			result.State = "partial"
			if ctx.Err() != nil {
				result.State = "cancelled"
			}
		}
	}()
	if duration < time.Millisecond || duration > 180*time.Second {
		failure = errors.New("采集时间必须有界且不超过180秒")
		return
	}
	if failure = recorder.Start(ctx); failure != nil {
		result.Restored = true
		return
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := route.Restore(cleanup)
		result.Restored = err == nil
		failure = errors.Join(failure, err)
	}()
	if failure = route.Apply(ctx); failure != nil {
		return
	}
	ready()
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		failure = ctx.Err()
	case <-timer.C:
	}
	return
}
