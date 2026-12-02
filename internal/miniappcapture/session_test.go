package miniappcapture

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type sessionRoute struct {
	events      *[]string
	fail        bool
	restoreFail bool
}

func (r sessionRoute) Apply(context.Context) error {
	*r.events = append(*r.events, "apply")
	if r.fail {
		return errors.New("apply lost")
	}
	return nil
}
func (r sessionRoute) Restore(context.Context) error {
	*r.events = append(*r.events, "restore")
	if r.restoreFail {
		return errors.New("restore failed")
	}
	return nil
}

type sessionRecorder struct {
	events *[]string
	fail   bool
}

func (r sessionRecorder) Start(context.Context) error {
	*r.events = append(*r.events, "start")
	if r.fail {
		return errors.New("missing trusted certificate")
	}
	return nil
}
func (r sessionRecorder) Stop() error { *r.events = append(*r.events, "stop"); return nil }
func TestMiniappSessionRestoresBeforeStoppingRecorder(t *testing.T) {
	events := []string{}
	state := RunSession(context.Background(), time.Millisecond, sessionRoute{events: &events}, sessionRecorder{events: &events}, func() { events = append(events, "ready") })
	if state.Error != "" || !state.Restored || !reflect.DeepEqual(events, []string{"start", "apply", "ready", "restore", "stop"}) {
		t.Fatalf("state=%+v order=%v", state, events)
	}
}
func TestMiniappSessionRestoresOnCancelAndLostApply(t *testing.T) {
	for _, failure := range []string{"cancel", "partial-apply", "restore-error", "recorder-not-ready"} {
		t.Run(failure, func(t *testing.T) {
			events := []string{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := sessionRoute{events: &events, fail: failure == "partial-apply", restoreFail: failure == "restore-error"}
			recorder := sessionRecorder{events: &events, fail: failure == "recorder-not-ready"}
			state := RunSession(ctx, time.Millisecond, r, recorder, func() {
				if failure == "cancel" {
					cancel()
				}
			})
			if state.Error == "" {
				t.Fatal("failure hidden")
			}
			if failure == "recorder-not-ready" {
				if !reflect.DeepEqual(events, []string{"start", "stop"}) {
					t.Fatalf("changed routes before recorder readiness: %v", events)
				}
			} else {
				if len(events) < 3 || events[len(events)-2] != "restore" || events[len(events)-1] != "stop" {
					t.Fatalf("missing cleanup: %v", events)
				}
			}
			if failure == "restore-error" && state.Restored {
				t.Fatal("failed restoration reported as restored")
			}
		})
	}
}
